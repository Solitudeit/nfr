package server

import (
	"io"
	"net"
	"sync"
	"time"

	"github.com/solitudeit/nfr/internal/store"
)

// Bandwidth shaping without any third party dependency. Each tunnel gets one
// tunnelLimit with a token bucket per direction; every connection on the
// tunnel shares the same buckets, so the cap applies to the tunnel as a whole
// rather than per connection. Small bursts are allowed (one second of slack),
// which keeps TLS handshakes and DNS style request/response patterns fluid.

const throttleChunk = 32 << 10 // slice large writes so the bucket shapes the flow

// bucket is a byte oriented token bucket that unblocks immediately when closed.
type bucket struct {
	mu     sync.Mutex
	rate   float64 // refill speed in bytes per second
	burst  float64 // capacity: one second of slack
	tokens float64
	last   time.Time
	done   <-chan struct{}
}

func newBucket(rateKB int) *bucket {
	return newCancelableBucket(rateKB, nil)
}

func newCancelableBucket(rateKB int, done <-chan struct{}) *bucket {
	r := float64(rateKB) * 1024
	return &bucket{rate: r, burst: r, tokens: r, last: time.Now(), done: done}
}

// take accounts for n bytes, waiting as long as the bucket needs to refill, or
// returning immediately if the limiter was closed (disable / quota-pause / shutdown).
// A nil bucket is an unlimited bucket.
func (b *bucket) take(n int) {
	if b == nil || n <= 0 {
		return
	}
	for remain := n; remain > 0; {
		if b.done != nil {
			select {
			case <-b.done:
				return
			default:
			}
		}
		chunk := remain
		if float64(chunk) > b.burst {
			chunk = int(b.burst)
		}
		if d := b.reserve(chunk); d > 0 {
			if b.done == nil {
				time.Sleep(d)
			} else {
				timer := time.NewTimer(d)
				select {
				case <-timer.C:
				case <-b.done:
					timer.Stop()
					return
				}
			}
		}
		remain -= chunk
	}
}

// reserve consumes n tokens and returns how long to wait before sending.
// The wait covers the current shortfall only; the n bytes are charged in
// full regardless, so a writer that outruns the bucket does not loop hot:
// its next bytes are already paid for by future refills, and concurrent
// writers on the same tunnel queue behind the same debt. Charging the
// shortfall instead (tokens -= need) would compound the debt on every
// already-overdrawn call and let traffic run faster than the rate.
func (b *bucket) reserve(n int) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.tokens += now.Sub(b.last).Seconds() * b.rate
	if b.tokens > b.burst {
		b.tokens = b.burst
	}
	b.last = now
	if b.tokens >= float64(n) {
		b.tokens -= float64(n)
		return 0
	}
	wait := (float64(n) - b.tokens) / b.rate
	b.tokens -= float64(n)
	return time.Duration(wait * float64(time.Second))
}

// tunnelLimit is one tunnel's shared per direction budget.
type tunnelLimit struct {
	rateKB    int
	up        *bucket // visitor -> origin (traffic in)
	down      *bucket // origin -> visitor (traffic out)
	done      chan struct{}
	closeOnce sync.Once
}

func newTunnelLimit(rateKB int) *tunnelLimit {
	done := make(chan struct{})
	return &tunnelLimit{
		rateKB: rateKB,
		up:     newCancelableBucket(rateKB, done),
		down:   newCancelableBucket(rateKB, done),
		done:   done,
	}
}

func (l *tunnelLimit) close() {
	if l == nil {
		return
	}
	l.closeOnce.Do(func() {
		if l.done != nil {
			close(l.done)
		}
	})
}

// effectiveBandwidthKBWithState computes the effective KB/s cap for tunnel t
// considering both t.BandwidthKB and its owner's MaxBandwidthKB quota.
func effectiveBandwidthKBWithState(st *store.State, t store.Tunnel) int {
	rateKB := t.BandwidthKB
	if t.OwnerID != "" && st != nil {
		if u, ok := st.UserByID(t.OwnerID); ok && u.Role != store.RoleAdmin && u.MaxBandwidthKB > 0 {
			if rateKB <= 0 || u.MaxBandwidthKB < rateKB {
				rateKB = u.MaxBandwidthKB
			}
		}
	}
	return rateKB
}

// effectiveBandwidthKB returns the effective KB/s cap for tunnel t.
func (s *Server) effectiveBandwidthKB(t store.Tunnel) int {
	rateKB := t.BandwidthKB
	if t.OwnerID != "" && s.st != nil {
		_ = s.st.View(func(st *store.State) error {
			rateKB = effectiveBandwidthKBWithState(st, t)
			return nil
		})
	}
	return rateKB
}

// limiterFor returns the tunnel's limiter, preferring the lock-free pre-resolved
// map inside the atomic routeTable and falling back to on-demand creation when
// reconcile() hasn't run yet (e.g. direct unit tests). Returns nil when unlimited.
func (s *Server) limiterFor(t store.Tunnel) *tunnelLimit {
	if rt := s.routes.Load(); rt != nil {
		if l, ok := rt.limitsByTunnel[t.ID]; ok {
			return l
		}
		// If the tunnel is present in the atomic route table with no limiter,
		// it is unlimited — avoid touching s.st or s.mu on the hot path.
		if rt.activeIDs[t.ID] {
			return nil
		}
	}
	rateKB := s.effectiveBandwidthKB(t)
	if rateKB <= 0 {
		return nil
	}
	var old *tunnelLimit
	s.mu.Lock()
	l := s.limits[t.ID]
	if l == nil || l.rateKB != rateKB {
		old = l
		l = newTunnelLimit(rateKB)
		s.limits[t.ID] = l
	}
	s.mu.Unlock()
	old.close()
	return l
}

// syncLimitsForState reconciles s.limits against the active tunnel snapshot,
// closing any removed/changed limiters immediately and returning an immutable
// map for lock-free lookups inside routeTable.
func (s *Server) syncLimitsForState(st *store.State, disabledUsers map[string]bool) map[string]*tunnelLimit {
	desiredRates := make(map[string]int, len(st.Tunnels))
	for _, t := range st.Tunnels {
		if !t.Enabled || disabledUsers[t.OwnerID] {
			continue
		}
		if rateKB := effectiveBandwidthKBWithState(st, t); rateKB > 0 {
			desiredRates[t.ID] = rateKB
		}
	}
	out := make(map[string]*tunnelLimit, len(desiredRates))
	var closed []*tunnelLimit
	s.mu.Lock()
	for id, l := range s.limits {
		rateKB, keep := desiredRates[id]
		if !keep || l.rateKB != rateKB {
			closed = append(closed, l)
			delete(s.limits, id)
		}
	}
	for id, rateKB := range desiredRates {
		l := s.limits[id]
		if l == nil {
			l = newTunnelLimit(rateKB)
			s.limits[id] = l
		}
		out[id] = l
	}
	s.mu.Unlock()
	for _, l := range closed {
		l.close()
	}
	return out
}

// clearLimitBucket forgets only the bandwidth shaping buckets for id,
// preserving the quota flush baseline in s.flushed while the tunnel still
// exists in metrics (e.g. when paused for exceeding its monthly quota).
func (s *Server) clearLimitBucket(id string) {
	s.mu.Lock()
	old := s.limits[id]
	delete(s.limits, id)
	s.mu.Unlock()
	old.close()
}

// dropLimit forgets a tunnel's limiter and usage flush baseline (call only when
// the tunnel and its metrics counter are being removed).
func (s *Server) dropLimit(id string) {
	s.mu.Lock()
	old := s.limits[id]
	delete(s.limits, id)
	delete(s.flushed, id)
	s.mu.Unlock()
	old.close()
}

// closeAllLimits wakes any goroutines sleeping in token-bucket waits on shutdown.
func (s *Server) closeAllLimits() {
	s.mu.Lock()
	all := make([]*tunnelLimit, 0, len(s.limits))
	for id, l := range s.limits {
		all = append(all, l)
		delete(s.limits, id)
	}
	s.mu.Unlock()
	for _, l := range all {
		l.close()
	}
}

// pruneLimits forgets limiters of tunnels that vanished or were disabled;
// kept for backward compatibility with callers outside reconcile().
func (s *Server) pruneLimits(tunnels []store.Tunnel) {
	keep := make(map[string]bool, len(tunnels))
	for _, t := range tunnels {
		if t.Enabled {
			keep[t.ID] = true
		}
	}
	var closed []*tunnelLimit
	s.mu.Lock()
	for id, l := range s.limits {
		if !keep[id] {
			closed = append(closed, l)
			delete(s.limits, id)
		}
	}
	s.mu.Unlock()
	for _, l := range closed {
		l.close()
	}
}

// ---------------------------------------------------------------------------
// throttling wrappers

// throttledConn caps a visitor connection in both directions.
type throttledConn struct {
	net.Conn
	up   *bucket // reads from the visitor
	down *bucket // writes to the visitor
}

func (c *throttledConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.up.take(n)
	}
	return n, err
}

func (c *throttledConn) Write(p []byte) (int, error) {
	return writeThrottled(c.Conn, c.down, p)
}

// writeThrottled sends p through b in chunks, yielding to the bucket between
// chunks so io.Copy sized buffers do not bypass the cap.
func writeThrottled(w io.Writer, b *bucket, p []byte) (int, error) {
	if b == nil {
		return w.Write(p)
	}
	total := 0
	for total < len(p) {
		end := total + throttleChunk
		if end > len(p) {
			end = len(p)
		}
		b.take(end - total)
		n, err := w.Write(p[total:end])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
