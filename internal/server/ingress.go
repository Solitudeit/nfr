package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/solitudeit/nfr/internal/metrics"
	"github.com/solitudeit/nfr/internal/proto"
	"github.com/solitudeit/nfr/internal/store"
	"github.com/solitudeit/nfr/internal/transport"
)

// routeTable is an immutable snapshot of active tunnels and pre-resolved
// bandwidth limiters indexed for O(1) lock-free lookups on the TCP, UDP,
// and HTTP ingress hot paths.
type routeTable struct {
	tcpByPort      map[int]store.Tunnel
	udpByPort      map[int]store.Tunnel
	httpByHost     map[string]store.Tunnel
	activeIDs      map[string]bool
	limitsByTunnel map[string]*tunnelLimit
}

// reconcile opens and closes public listeners to match the registry. TCP and
// HTTP tunnels share the TCP port space; UDP tunnels listen in their own.
func (s *Server) reconcile() {
	st := s.st.Snapshot()
	disabledUsers := make(map[string]bool)
	for _, u := range st.Users {
		if u.Disabled {
			disabledUsers[u.ID] = true
		}
	}
	limitsByTunnel := s.syncLimitsForState(&st, disabledUsers)
	s.pruneHTTPProxies(&st, disabledUsers)
	desired := make(map[int]store.Tunnel, len(st.Tunnels))
	udpDesired := make(map[int]store.Tunnel)
	activeIDs := make(map[string]bool, len(st.Tunnels))
	rt := &routeTable{
		tcpByPort:      make(map[int]store.Tunnel, len(st.Tunnels)),
		udpByPort:      make(map[int]store.Tunnel),
		httpByHost:     make(map[string]store.Tunnel),
		activeIDs:      activeIDs,
		limitsByTunnel: limitsByTunnel,
	}
	for _, t := range st.Tunnels {
		if !t.Enabled || disabledUsers[t.OwnerID] {
			continue
		}
		activeIDs[t.ID] = true
		if t.Type == store.TunnelHTTP {
			for _, h := range t.Hosts {
				lh := strings.ToLower(strings.TrimSpace(h))
				if lh != "" {
					if _, exists := rt.httpByHost[lh]; !exists {
						rt.httpByHost[lh] = t
					}
				}
			}
		}
		if t.RemotePort <= 0 {
			continue
		}
		// TCP tunnels always own port(s); HTTP tunnels can own a single port;
		// UDP tunnels listen in their own independent port space.
		endPort := t.PortEnd()
		if t.Type == store.TunnelUDP {
			for p := t.RemotePort; p <= endPort; p++ {
				udpDesired[p] = t
				rt.udpByPort[p] = t
			}
			continue
		}
		for p := t.RemotePort; p <= endPort; p++ {
			desired[p] = t
			rt.tcpByPort[p] = t
		}
	}
	s.routes.Store(rt)

	var closePLs []*portListener
	s.mu.Lock()
	for port, pl := range s.listeners {
		t, ok := desired[port]
		if !ok || pl.typ != t.Type {
			closePLs = append(closePLs, pl)
			delete(s.listeners, port)
		}
	}
	for port, conn := range s.udpListeners {
		if _, ok := udpDesired[port]; !ok {
			conn.Close()
			delete(s.udpListeners, port)
		}
	}
	var open []int
	for port := range desired {
		if _, ok := s.listeners[port]; !ok {
			open = append(open, port)
		}
	}
	var openUDP []int
	for port := range udpDesired {
		if _, ok := s.udpListeners[port]; !ok {
			openUDP = append(openUDP, port)
		}
	}
	s.mu.Unlock()

	for _, pl := range closePLs {
		pl.close()
	}
	s.pruneUDPSessionsForActive(udpDesired)
	s.closeActiveConnsForInactive(activeIDs)

	lc := transport.ListenConfig()
	failedByTunnel := make(map[string][]int)
	for _, port := range open {
		t := desired[port]
		ln, err := lc.Listen(context.Background(), "tcp", fmt.Sprintf(":%d", port))
		if err != nil {
			s.lg.Warn("cannot open public port", "port", port, "tunnel", t.Name, "err", err)
			failedByTunnel[t.ID] = append(failedByTunnel[t.ID], port)
			continue
		}
		typ := t.Type
		pl := &portListener{ln: ln, typ: typ}
		if typ == store.TunnelHTTP {
			pl.httpSrv = s.newHTTPPortServer(port)
		}
		s.mu.Lock()
		s.listeners[port] = pl
		s.mu.Unlock()
		s.wg.Add(1)
		go func(port int, pl *portListener) {
			defer s.wg.Done()
			if pl.httpSrv != nil {
				_ = pl.httpSrv.Serve(pl.ln)
				return
			}
			s.servePort(port, pl.ln)
		}(port, pl)
		s.lg.Info("public port open", "port", port, "tunnel", t.Name)
	}
	for _, port := range openUDP {
		t := udpDesired[port]
		conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: port})
		if err != nil {
			s.lg.Warn("cannot open public udp port", "port", port, "tunnel", t.Name, "err", err)
			failedByTunnel[t.ID] = append(failedByTunnel[t.ID], port)
			continue
		}
		transport.TuneUDPConn(conn)
		s.mu.Lock()
		s.udpListeners[port] = conn
		s.mu.Unlock()
		s.wg.Add(1)
		go func(port int, conn *net.UDPConn, t store.Tunnel) {
			defer s.wg.Done()
			s.serveUDPPort(port, conn, t)
		}(port, conn, t)
		s.lg.Info("public udp port open", "port", port, "tunnel", t.Name)
	}

	// Keep failedPorts accurate across reconciles (retains previously failed ports
	// that are still desired and still unbound, drops resolved or disabled ones).
	s.mu.Lock()
	nextFailed := make(map[string][]int, len(failedByTunnel))
	for port, t := range desired {
		if _, ok := s.listeners[port]; !ok {
			nextFailed[t.ID] = append(nextFailed[t.ID], port)
		}
	}
	for port, t := range udpDesired {
		if _, ok := s.udpListeners[port]; !ok {
			nextFailed[t.ID] = append(nextFailed[t.ID], port)
		}
	}
	s.failedPorts = nextFailed
	s.mu.Unlock()
}

func (s *Server) servePort(port int, ln net.Listener) {
	var delay time.Duration
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if delay == 0 {
				delay = 5 * time.Millisecond
			} else {
				delay *= 2
			}
			if delay > time.Second {
				delay = time.Second
			}
			select {
			case <-time.After(delay):
				continue
			case <-s.done():
				return
			}
		}
		delay = 0
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleTCP(c, port)
		}()
	}
}

// newHTTPPortServer builds an HTTP server for a dedicated public port. The
// tunnel is looked up per request so toggling it off takes effect immediately.
func (s *Server) newHTTPPortServer(port int) *http.Server {
	return &http.Server{
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       90 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t, ok, _ := s.tunnelByPort(port)
			if !ok || !t.Enabled {
				http.Error(w, "nfr: no tunnel is listening on this port", http.StatusBadGateway)
				return
			}
			s.proxyHTTP(w, r, t)
		}),
	}
}

func (s *Server) done() <-chan struct{} {
	if s.ctx == nil {
		return make(chan struct{})
	}
	return s.ctx.Done()
}

func (s *Server) tunnelByPort(port int) (store.Tunnel, bool, string) {
	if rt := s.routes.Load(); rt != nil {
		t, ok := rt.tcpByPort[port]
		return t, ok, t.NodeID
	}
	var (
		out  store.Tunnel
		okf  bool
		node string
	)
	_ = s.st.View(func(st *store.State) error {
		for _, t := range st.Tunnels {
			if (t.Type == store.TunnelTCP || t.Type == store.TunnelHTTP) && t.ContainsPort(port) {
				out, okf, node = t, true, t.NodeID
				return nil
			}
		}
		return nil
	})
	return out, okf, node
}

func (s *Server) trackConn(tunnelID string, c io.Closer) {
	if tunnelID == "" || c == nil {
		return
	}
	s.connsMu.Lock()
	if s.activeConns == nil {
		s.activeConns = make(map[string]map[io.Closer]struct{})
	}
	m := s.activeConns[tunnelID]
	if m == nil {
		m = make(map[io.Closer]struct{})
		s.activeConns[tunnelID] = m
	}
	m[c] = struct{}{}
	s.connsMu.Unlock()
}

func (s *Server) untrackConn(tunnelID string, c io.Closer) {
	if tunnelID == "" || c == nil {
		return
	}
	s.connsMu.Lock()
	if m := s.activeConns[tunnelID]; m != nil {
		delete(m, c)
		if len(m) == 0 {
			delete(s.activeConns, tunnelID)
		}
	}
	s.connsMu.Unlock()
}

// closeActiveConnsForInactive immediately severs long-lived TCP/HTTP data
// connections belonging to tunnels that were disabled, deleted, quota-paused,
// or whose owner was disabled.
func (s *Server) closeActiveConnsForInactive(activeIDs map[string]bool) {
	var toClose []io.Closer
	s.connsMu.Lock()
	for tid, m := range s.activeConns {
		if !activeIDs[tid] {
			for c := range m {
				toClose = append(toClose, c)
			}
			delete(s.activeConns, tid)
		}
	}
	s.connsMu.Unlock()
	for _, c := range toClose {
		_ = c.Close()
	}
}

func (s *Server) closeAllActiveConns() {
	var toClose []io.Closer
	s.connsMu.Lock()
	for tid, m := range s.activeConns {
		for c := range m {
			toClose = append(toClose, c)
		}
		delete(s.activeConns, tid)
	}
	s.connsMu.Unlock()
	for _, c := range toClose {
		_ = c.Close()
	}
}

func (s *Server) handleTCP(c net.Conn, port int) {
	t, ok, _ := s.tunnelByPort(port)
	if !ok || !t.Enabled {
		c.Close()
		return
	}
	transport.TuneTCPConn(c)
	if lim := s.limiterFor(t); lim != nil {
		c = &throttledConn{Conn: c, up: lim.up, down: lim.down}
	}
	ctr := s.met.For(t.ID)
	ctr.Conns.Add(1)
	ctr.Active.Add(1)
	defer ctr.Active.Add(-1)

	stream, err := s.openStream(t.NodeID, &proto.StreamHeader{
		Tunnel: t.ID,
		Remote: c.RemoteAddr().String(),
		Port:   t.LocalPortFor(port),
	})
	if err != nil {
		ctr.Errs.Add(1)
		s.lg.Debug("tunnel offline", "tunnel", t.Name, "err", err)
		c.Close()
		return
	}
	// A stream only exists once the agent accepted it, so any earlier
	// "cannot reach the inner address" report is stale.
	s.clearTargetDown(t.ID)
	s.trackConn(t.ID, c)
	s.trackConn(t.ID, stream)
	defer func() {
		s.untrackConn(t.ID, c)
		s.untrackConn(t.ID, stream)
	}()
	proxyCount(c, stream, ctr)
}

type countingWriter struct {
	w   io.Writer
	ctr *atomic.Int64
}

func (cw *countingWriter) Write(p []byte) (int, error) {
	n, err := cw.w.Write(p)
	if n > 0 {
		cw.ctr.Add(int64(n))
	}
	return n, err
}

// proxyCount copies both directions using pooled 64 KiB buffers and records
// traffic continuously per chunk so live dashboard rates and quotas update
// during long-lived / large transfers.
func proxyCount(a, b net.Conn, ctr *metrics.Counter) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = transport.CopyBuffer(&countingWriter{w: b, ctr: &ctr.In}, a)
		halfClose(b)
	}()
	go func() {
		defer wg.Done()
		_, _ = transport.CopyBuffer(&countingWriter{w: a, ctr: &ctr.Out}, b)
		halfClose(a)
	}()
	wg.Wait()
	a.Close()
	b.Close()
}

// halfClose sends a FIN if the connection supports it; a yamux stream treats
// Close as a half close, which lets the peer drain what is still queued.
func halfClose(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}

// ---------------------------------------------------------------------------
// HTTP tunnels

func (s *Server) findHTTPTunnel(host string) (store.Tunnel, bool) {
	if rt := s.routes.Load(); rt != nil {
		t, ok := rt.httpByHost[strings.ToLower(strings.TrimSpace(host))]
		return t, ok
	}
	var (
		out store.Tunnel
		okf bool
	)
	_ = s.st.View(func(st *store.State) error {
		for _, t := range st.Tunnels {
			if !t.Enabled || t.Type != store.TunnelHTTP {
				continue
			}
			if t.OwnerID != "" {
				if u, ok := st.UserByID(t.OwnerID); ok && u.Disabled {
					continue
				}
			}
			for _, h := range t.Hosts {
				if strings.EqualFold(h, host) {
					out, okf = t, true
					return nil
				}
			}
		}
		return nil
	})
	return out, okf
}

func (s *Server) serveTunnelHTTP(w http.ResponseWriter, r *http.Request) bool {
	// On TLS the SNI is the most reliable name: clients that reuse one
	// connection for several hosts still send the right SNI per connection.
	var t store.Tunnel
	ok := false
	if r.TLS != nil && r.TLS.ServerName != "" {
		t, ok = s.findHTTPTunnel(r.TLS.ServerName)
	}
	if !ok {
		t, ok = s.findHTTPTunnel(stripPort(r.Host))
	}
	if !ok {
		return false
	}
	s.proxyHTTP(w, r, t)
	return true
}

// httpTunnelProxy caches a pooled http.Transport and ReverseProxy for one HTTP
// tunnel so consecutive visitor requests reuse yamux streams and keep-alive
// connections to the private service instead of dialling per request.
type httpTunnelProxy struct {
	nodeID      string
	local       string
	name        string
	bandwidthKB int
	sess        *agentSession
	tr          *http.Transport
	rp          *httputil.ReverseProxy
}

func (p *httpTunnelProxy) close() {
	if p != nil && p.tr != nil {
		p.tr.CloseIdleConnections()
	}
}

// httpStreamConn wraps a yamux stream with bidirectional traffic accounting
// and optional token-bucket pacing. On a stream dialled toward the agent,
// Write carries visitor->origin traffic (In) and Read carries origin->visitor
// traffic (Out).
type httpStreamConn struct {
	net.Conn
	srv      *Server
	tunnelID string
	ctr      *metrics.Counter
	lim      *tunnelLimit
}

func (c *httpStreamConn) Close() error {
	if c.srv != nil {
		c.srv.untrackConn(c.tunnelID, c)
	}
	return c.Conn.Close()
}

func (c *httpStreamConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		if c.lim != nil {
			c.lim.down.take(n)
		}
		c.ctr.Out.Add(int64(n))
	}
	return n, err
}

func (c *httpStreamConn) Write(p []byte) (int, error) {
	if c.lim != nil {
		n, err := writeThrottled(c.Conn, c.lim.up, p)
		if n > 0 {
			c.ctr.In.Add(int64(n))
		}
		return n, err
	}
	n, err := c.Conn.Write(p)
	if n > 0 {
		c.ctr.In.Add(int64(n))
	}
	return n, err
}

type httpClientIPKey struct{}

func (s *Server) httpProxyFor(t store.Tunnel) (*httpTunnelProxy, error) {
	sess := s.sessionFor(t.NodeID)
	if sess == nil || sess.sess == nil {
		return nil, errors.New("node offline")
	}

	effBW := s.effectiveBandwidthKB(t)
	s.mu.Lock()
	if cur := s.httpProxies[t.ID]; cur != nil &&
		cur.nodeID == t.NodeID &&
		cur.local == t.Local &&
		cur.name == t.Name &&
		cur.bandwidthKB == effBW &&
		cur.sess == sess {
		s.mu.Unlock()
		return cur, nil
	}
	old := s.httpProxies[t.ID]
	s.mu.Unlock()

	ctr := s.met.For(t.ID)
	lim := s.limiterFor(t)
	tunnelID := t.ID
	nodeID := t.NodeID
	tunnelName := t.Name

	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			remote, _ := ctx.Value(httpClientIPKey{}).(string)
			st, err := s.openStream(nodeID, &proto.StreamHeader{Tunnel: tunnelID, Remote: remote})
			if err != nil {
				return nil, err
			}
			hc := &httpStreamConn{Conn: st, srv: s, tunnelID: tunnelID, ctr: ctr, lim: lim}
			s.trackConn(tunnelID, hc)
			return hc, nil
		},
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		ExpectContinueTimeout: time.Second,
		DisableCompression:    true,
	}

	rp := &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = "nfr-tunnel.internal"
			pr.Out.Host = pr.In.Host
			ip := clientIP(pr.In)
			if prior := pr.In.Header.Get("X-Forwarded-For"); prior != "" {
				pr.Out.Header.Set("X-Forwarded-For", prior+", "+ip)
			} else {
				pr.Out.Header.Set("X-Forwarded-For", ip)
			}
			pr.Out.Header.Set("X-Forwarded-Proto", schemeOf(pr.In))
			pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
			pr.Out.Header.Set("X-Nfr-Tunnel", tunnelName)
		},
		ModifyResponse: func(resp *http.Response) error {
			// Receiving response headers proves the agent dialled the local
			// service successfully, so clear any stale TargetDown report.
			s.clearTargetDown(tunnelID)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			ctr.Errs.Add(1)
			if strings.Contains(err.Error(), "node offline") {
				http.Error(w, "nfr: tunnel node is offline", http.StatusBadGateway)
				return
			}
			http.Error(w, "nfr: bad response from node", http.StatusBadGateway)
		},
	}

	p := &httpTunnelProxy{
		nodeID:      t.NodeID,
		local:       t.Local,
		name:        t.Name,
		bandwidthKB: effBW,
		sess:        sess,
		tr:          tr,
		rp:          rp,
	}

	s.mu.Lock()
	if s.httpProxies == nil {
		s.httpProxies = make(map[string]*httpTunnelProxy)
	}
	s.httpProxies[t.ID] = p
	s.mu.Unlock()
	old.close()
	return p, nil
}

func (s *Server) pruneHTTPProxies(st *store.State, disabledUsers map[string]bool) {
	desired := make(map[string]store.Tunnel, len(st.Tunnels))
	for _, t := range st.Tunnels {
		if t.Enabled && t.Type == store.TunnelHTTP && !disabledUsers[t.OwnerID] {
			desired[t.ID] = t
		}
	}
	var drop []*httpTunnelProxy
	s.mu.Lock()
	for id, p := range s.httpProxies {
		t, ok := desired[id]
		if !ok || p.nodeID != t.NodeID || p.local != t.Local || p.name != t.Name || p.bandwidthKB != effectiveBandwidthKBWithState(st, t) {
			drop = append(drop, p)
			delete(s.httpProxies, id)
		}
	}
	s.mu.Unlock()
	for _, p := range drop {
		p.close()
	}
}

func (s *Server) dropHTTPProxiesForNode(nodeID string) {
	var drop []*httpTunnelProxy
	s.mu.Lock()
	for id, p := range s.httpProxies {
		if p.nodeID == nodeID {
			drop = append(drop, p)
			delete(s.httpProxies, id)
		}
	}
	s.mu.Unlock()
	for _, p := range drop {
		p.close()
	}
}

func (s *Server) closeAllHTTPProxies() {
	var drop []*httpTunnelProxy
	s.mu.Lock()
	for id, p := range s.httpProxies {
		drop = append(drop, p)
		delete(s.httpProxies, id)
	}
	s.mu.Unlock()
	for _, p := range drop {
		p.close()
	}
}

// proxyHTTP forwards one HTTP (or WebSocket/Upgrade) exchange to the tunnel's
// node using a pooled ReverseProxy.
func (s *Server) proxyHTTP(w http.ResponseWriter, r *http.Request, t store.Tunnel) {
	ctr := s.met.For(t.ID)
	ctr.Conns.Add(1)
	ctr.Active.Add(1)
	defer ctr.Active.Add(-1)

	p, err := s.httpProxyFor(t)
	if err != nil {
		ctr.Errs.Add(1)
		http.Error(w, "nfr: tunnel node is offline", http.StatusBadGateway)
		return
	}
	req := r.WithContext(context.WithValue(r.Context(), httpClientIPKey{}, clientIP(r)))
	p.rp.ServeHTTP(w, req)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	// Behind a local reverse proxy (nginx, Caddy), trust its headers.
	if isLoopback(host) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			if i := strings.IndexByte(xff, ','); i > 0 {
				xff = xff[:i]
			}
			if v := strings.TrimSpace(xff); v != "" {
				return v
			}
		}
	}
	return host
}

func schemeOf(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if isLoopback(peerHost(r)) {
		switch p := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))); p {
		case "http", "https":
			return p
		}
	}
	return "http"
}

func peerHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
