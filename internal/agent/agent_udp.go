package agent

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/solitudeit/nfr/internal/proto"
	"github.com/solitudeit/nfr/internal/transport"
)

// The server sends one yamux stream per visitor address; every datagram the
// visitor sent is framed with a 2 byte big endian length prefix. The agent
// owns a single UDP socket towards the local service for the lifetime of the
// stream: framed bytes go out as datagrams, replies come back framed the
// same way.
const (
	udpIdleTimeout  = 90 * time.Second // no local replies -> tear the session down
	udpWriteTimeout = 5 * time.Second
	udpMaxPacket    = 65_507 // largest possible UDP payload
)

var agentUDPBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 2+udpMaxPacket)
		return &b
	},
}

// serveUDPStream proxies one visitor session between the server stream and
// the local UDP service. It returns when either side goes quiet or breaks.
func (a *Agent) serveUDPStream(st net.Conn, tunnelID, local string) {
	target, err := net.ResolveUDPAddr("udp", local)
	if err != nil {
		a.lg.Warn("bad udp local address", "tunnel", tunnelID, "local", local, "err", err)
		return
	}
	conn, err := net.DialUDP("udp", nil, target)
	if err != nil {
		a.lg.Warn("cannot reach local udp service", "tunnel", tunnelID, "local", local, "err", err)
		return
	}
	transport.TuneUDPConn(conn)
	defer conn.Close()

	done := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(done) }) }

	var wg sync.WaitGroup
	wg.Add(2)

	// Server -> local service: framed visitor datagrams.
	go func() {
		defer wg.Done()
		defer stop()
		bp := agentUDPBufPool.Get().(*[]byte)
		defer agentUDPBufPool.Put(bp)
		buf := *bp
		for {
			_ = st.SetReadDeadline(time.Now().Add(udpIdleTimeout))
			if _, err := io.ReadFull(st, buf[:2]); err != nil {
				return
			}
			size := int(binary.BigEndian.Uint16(buf[:2]))
			if size == 0 || size > udpMaxPacket {
				return
			}
			if _, err := io.ReadFull(st, buf[2:2+size]); err != nil {
				return
			}
			if _, err := conn.Write(buf[2 : 2+size]); err != nil {
				return
			}
		}
	}()

	// Local service -> server: local datagrams, framed in-place without extra allocs.
	go func() {
		defer wg.Done()
		defer stop()
		bp := agentUDPBufPool.Get().(*[]byte)
		defer agentUDPBufPool.Put(bp)
		buf := *bp
		for {
			_ = conn.SetReadDeadline(time.Now().Add(udpIdleTimeout))
			n, err := conn.Read(buf[2:])
			if err != nil {
				if errors.Is(err, net.ErrClosed) || isTimeout(err) {
					return
				}
				return
			}
			binary.BigEndian.PutUint16(buf[:2], uint16(n))
			_ = st.SetWriteDeadline(time.Now().Add(udpWriteTimeout))
			if _, err := st.Write(buf[:2+n]); err != nil {
				return
			}
		}
	}()

	<-done
	_ = conn.SetDeadline(time.Now())
	_ = st.SetDeadline(time.Now())
	conn.Close()
	st.Close()
	wg.Wait()
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// replaceHostPort substitutes the port portion of a host:port target while
// preserving IPv4/IPv6 formatting cleanly for port-range tunnels.
func replaceHostPort(addr string, port int) string {
	if port <= 0 || port > 65535 {
		return addr
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

type agentDgramFlow struct {
	tunnelID   string
	targetPort uint16
	flowID     uint32
	conn       *net.UDPConn
}

// datagramLoop receives native RFC 9221 QUIC unreliable UDP datagrams from the
// server, forwards each flow over a dedicated local UDP socket, and sends local
// replies back as QUIC datagrams (zero head-of-line blocking or retransmit jitter).
func (a *Agent) datagramLoop(ctx context.Context, sess transport.MuxSession, stop <-chan struct{}) {
	dctx, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-stop:
			cancel()
		case <-dctx.Done():
		}
	}()

	var (
		mu    sync.Mutex
		flows = make(map[uint32]*agentDgramFlow)
	)
	closeFlow := func(flowID uint32, f *agentDgramFlow) {
		mu.Lock()
		if cur, ok := flows[flowID]; ok && cur == f {
			delete(flows, flowID)
		}
		mu.Unlock()
		_ = f.conn.Close()
	}
	defer func() {
		cancel()
		mu.Lock()
		all := make([]*agentDgramFlow, 0, len(flows))
		for id, f := range flows {
			all = append(all, f)
			delete(flows, id)
		}
		mu.Unlock()
		for _, f := range all {
			_ = f.conn.Close()
		}
	}()

	for {
		raw, err := sess.ReceiveDatagram(dctx)
		if err != nil {
			return
		}
		dg, err := proto.DecodeUDPDatagram(raw)
		if err != nil || len(dg.Payload) == 0 {
			continue
		}

		mu.Lock()
		flow := flows[dg.FlowID]
		mu.Unlock()

		if flow == nil {
			a.mu.Lock()
			route, ok := a.routes[dg.TunnelID]
			a.mu.Unlock()
			if !ok || route.kind != "udp" {
				continue
			}
			target := route.local
			if dg.TargetPort > 0 {
				target = replaceHostPort(route.local, int(dg.TargetPort))
			}
			uaddr, err := net.ResolveUDPAddr("udp", target)
			if err != nil {
				continue
			}
			conn, err := net.DialUDP("udp", nil, uaddr)
			if err != nil {
				continue
			}
			transport.TuneUDPConn(conn)
			f := &agentDgramFlow{
				tunnelID:   dg.TunnelID,
				targetPort: dg.TargetPort,
				flowID:     dg.FlowID,
				conn:       conn,
			}
			mu.Lock()
			if existing, exists := flows[dg.FlowID]; exists {
				mu.Unlock()
				_ = conn.Close()
				flow = existing
			} else {
				flows[dg.FlowID] = f
				mu.Unlock()
				flow = f
				go func(fl *agentDgramFlow) {
					defer closeFlow(fl.flowID, fl)
					bp := agentUDPBufPool.Get().(*[]byte)
					defer agentUDPBufPool.Put(bp)
					buf := *bp
					var out []byte
					for {
						_ = fl.conn.SetReadDeadline(time.Now().Add(udpIdleTimeout))
						n, err := fl.conn.Read(buf)
						if err != nil {
							return
						}
						if n == 0 {
							continue
						}
						pkt, err := proto.EncodeUDPDatagram(out, proto.UDPDatagram{
							TunnelID:   fl.tunnelID,
							TargetPort: fl.targetPort,
							FlowID:     fl.flowID,
							Payload:    buf[:n],
						})
						if err != nil {
							continue
						}
						out = pkt
						if err := sess.SendDatagram(pkt); err != nil {
							if transport.IsDatagramTooLarge(err) {
								continue
							}
							return
						}
					}
				}(f)
			}
		}

		if _, err := flow.conn.Write(dg.Payload); err != nil {
			closeFlow(flow.flowID, flow)
		}
	}
}
