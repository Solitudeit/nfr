// Package agent maintains the outbound connection from a private machine to
// one NFR server and forwards the streams the server opens back to local
// services.
package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/solitudeit/nfr/internal/auth"
	"github.com/solitudeit/nfr/internal/proto"
	"github.com/solitudeit/nfr/internal/transport"
	"github.com/solitudeit/nfr/internal/version"
)

// Options describes one server this agent connects to.
type Options struct {
	Addr      string // host:port of the control listener
	AuthToken string // shared auth_token from client.toml / client.yaml
	Name      string // node display name when connecting with AuthToken
	Proxies   []proto.ProxySpec
	Token     string // legacy per-node token minted by nfrc join
	NodeID    string
	Pin       string
	// CA verifies the server with the system trust store instead of pinning
	// its certificate fingerprint (used when the server runs ACME).
	CA bool
	// Transport selects "tcp" (default: TLS 1.3 + TCP yamux),
	// "quic" (QUIC over UDP + native RFC 9221 UDP datagrams),
	// or "auto" (try QUIC then fall back to TCP).
	Transport string
	Logger    *slog.Logger
}

// tunnelRoute is the local destination of one tunnel plus how to talk to it.
type tunnelRoute struct {
	local string
	kind  string // store.TunnelTCP / store.TunnelHTTP / store.TunnelUDP
}

// Agent keeps a single connection alive.
type Agent struct {
	opt Options
	lg  *slog.Logger

	mu     sync.Mutex
	nodeID string                 // active node id returned by welcome
	routes map[string]tunnelRoute // tunnel id -> local destination
	sess   transport.MuxSession

	// ctrl is the control stream of the current session, guarded by wmu
	// because streams report dial failures from their own goroutines.
	ctrl     net.Conn
	wmu      sync.Mutex
	probeSem chan struct{}
}

// New builds an agent.
func New(opt Options) *Agent {
	lg := opt.Logger
	if lg == nil {
		lg = slog.Default()
	}
	return &Agent{
		opt:      opt,
		lg:       lg,
		routes:   map[string]tunnelRoute{},
		probeSem: make(chan struct{}, maxConcurrentProbes),
	}
}

// Local returns the address currently bound to a tunnel.
func (a *Agent) Local(tunnelID string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, ok := a.routes[tunnelID]
	if !ok {
		return "", false
	}
	return v.local, true
}

var (
	errKicked   = errors.New("kicked by server")
	errRejected = errors.New("rejected by server")
)

// Run dials the server until the context is cancelled, the server sends a kick
// frame, or the server permanently rejects the connection (e.g. unregistered or
// deleted tunnel).
func (a *Agent) Run(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errKicked) {
			a.mu.Lock()
			nid := a.nodeID
			a.mu.Unlock()
			if nid != "" {
				a.lg.Info(fmt.Sprintf("收到强制下线指令, 客户端已停止, RunId: %s", nid))
			} else {
				a.lg.Info("收到强制下线指令, 客户端已停止")
			}
			return
		}
		if errors.Is(err, errRejected) {
			reason := strings.TrimPrefix(err.Error(), errRejected.Error()+": ")
			a.lg.Error(fmt.Sprintf("启动失败, 客户端已停止, 原因: %s", reason))
			return
		}
		if time.Since(start) > 20*time.Second {
			backoff = time.Second
		}
		a.lg.Warn(fmt.Sprintf("连接断开, %s 后重连..., 原因: %v", backoff, err))
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (a *Agent) session(ctx context.Context) error {
	secret := a.opt.Token
	nodeID := a.opt.NodeID
	if nodeID == "" {
		secret = a.opt.AuthToken
	}
	if secret == "" {
		return errors.New("no auth_token configured; set auth_token in client.toml / client.yaml")
	}
	host, _, err := net.SplitHostPort(a.opt.Addr)
	if err != nil {
		return fmt.Errorf("bad server address %q: %w", a.opt.Addr, err)
	}
	if !a.opt.CA && strings.TrimSpace(a.opt.Pin) == "" {
		return fmt.Errorf("%w: 未配置服务端证书指纹 pin 且未启用 ca = true，拒绝建立未验证的 TLS 连接", errRejected)
	}
	a.lg.Info(fmt.Sprintf("连接节点: %s", a.opt.Addr))
	tlsCfg := transport.ClientConfig(host, a.opt.Pin)
	if a.opt.CA {
		tlsCfg = transport.PublicClientConfig(host)
	}
	sess, err := a.dialMux(ctx, a.opt.Addr, tlsCfg)
	if err != nil {
		return err
	}
	defer sess.Close()
	// Cancelling the context (Ctrl-C) must break the blocking frame read below,
	// so close the session instead of waiting for the read deadline.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			sess.Close()
		case <-stop:
		}
	}()
	ctrl, err := sess.Open()
	if err != nil {
		return err
	}
	defer ctrl.Close()

	hello := &proto.Frame{
		Type:        proto.TypeHello,
		Proto:       proto.Version,
		Node:        a.opt.Name,
		NodeID:      nodeID,
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		Version:     version.String(),
		Proxies:     a.opt.Proxies,
		SyncProxies: nodeID == "",
	}
	if err := proto.WriteFrame(ctrl, hello); err != nil {
		return err
	}
	_ = ctrl.SetReadDeadline(time.Now().Add(15 * time.Second))
	f, err := proto.ReadFrame(ctrl)
	if err != nil {
		return err
	}
	if f.Type == proto.TypeError {
		return fmt.Errorf("%w: %s", errRejected, f.Message)
	}
	if f.Type != proto.TypeChallenge {
		return fmt.Errorf("unexpected frame %q during handshake", f.Type)
	}
	mac := auth.MAC(auth.Hash(secret), f.Nonce)
	if err := proto.WriteFrame(ctrl, &proto.Frame{Type: proto.TypeAuth, MAC: mac}); err != nil {
		return err
	}
	f, err = proto.ReadFrame(ctrl)
	if err != nil {
		return err
	}
	if f.Type == proto.TypeError {
		return fmt.Errorf("%w: %s", errRejected, f.Message)
	}
	if f.Type != proto.TypeWelcome {
		return fmt.Errorf("unexpected frame %q after auth", f.Type)
	}
	_ = ctrl.SetReadDeadline(time.Time{})
	a.lg.Info(fmt.Sprintf("登录节点成功, RunId: %s, 传输: %s", f.NodeID, strings.ToUpper(sess.Transport())))
	pendingUpdateVer := strings.TrimSpace(f.LatestVersion)
	updateHintShown := false

	a.mu.Lock()
	a.nodeID = f.NodeID
	a.sess = sess
	a.ctrl = ctrl
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.sess = nil
		a.ctrl = nil
		a.routes = map[string]tunnelRoute{}
		a.mu.Unlock()
	}()

	go a.acceptLoop(ctx, sess)
	if sess.SupportsDatagrams() {
		go a.datagramLoop(ctx, sess, stop)
	}

	// Proactive client-side heartbeat (15s cadence, 45s read deadline) so NAT
	// drops or blackholed links recover rapidly instead of lingering 90s.
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if err := a.sendFrame(&proto.Frame{Type: proto.TypePing, TS: time.Now().UnixMilli()}); err != nil {
					sess.Close()
					return
				}
			case <-stop:
				return
			}
		}
	}()

	for {
		_ = ctrl.SetReadDeadline(time.Now().Add(45 * time.Second))
		f, err := proto.ReadFrame(ctrl)
		if err != nil {
			return err
		}
		switch f.Type {
		case proto.TypeConfig:
			a.applyConfig(f)
			if !updateHintShown && pendingUpdateVer != "" && version.IsNewer(pendingUpdateVer, version.Version) {
				updateHintShown = true
				a.lg.Warn(fmt.Sprintf("发现新版本: %s，请前往面板或 GitHub Releases 更新", pendingUpdateVer))
			}
		case proto.TypePing:
			// Echo server's TS verbatim so the server can compute exact RTT ms.
			ts := f.TS
			if ts == 0 {
				ts = time.Now().UnixMilli()
			}
			if err := a.sendFrame(&proto.Frame{Type: proto.TypePong, TS: ts}); err != nil {
				return err
			}
		case proto.TypePong:
		case proto.TypeProbe:
			a.handleProbe(ctx, f)
		case proto.TypeKick:
			return errKicked
		case proto.TypeError:
			return fmt.Errorf("server error: %s", f.Message)
		}
	}
}

// sendFrame writes one control frame, serialising writers: the session loop
// answers pings while streams may report a dead local service at any moment.
func (a *Agent) sendFrame(f *proto.Frame) error {
	a.mu.Lock()
	ctrl := a.ctrl
	a.mu.Unlock()
	if ctrl == nil {
		return errors.New("not connected")
	}
	a.wmu.Lock()
	defer a.wmu.Unlock()
	_ = ctrl.SetWriteDeadline(time.Now().Add(15 * time.Second))
	err := proto.WriteFrame(ctrl, f)
	_ = ctrl.SetWriteDeadline(time.Time{})
	return err
}

// reportDialFailed tells the server that this tunnel's inner address refused
// the connection, so the console can say 目标不可达 instead of guessing.
func (a *Agent) reportDialFailed(tunnelID, local string, cause error) {
	msg := local
	if cause != nil {
		msg = local + ": " + cause.Error()
	}
	a.mu.Lock()
	nid := a.nodeID
	a.mu.Unlock()
	if nid == "" {
		nid = a.opt.NodeID
	}
	_ = a.sendFrame(&proto.Frame{
		Type: proto.TypeDialFailed, NodeID: nid,
		Code: tunnelID, Message: msg, TS: time.Now().Unix(),
	})
}

func (a *Agent) applyConfig(f *proto.Frame) {
	next := make(map[string]tunnelRoute, len(f.Tunnels))
	for _, t := range f.Tunnels {
		next[t.ID] = tunnelRoute{local: t.Local, kind: t.Type}
	}
	a.mu.Lock()
	old := a.routes
	a.routes = next
	a.mu.Unlock()
	for _, t := range f.Tunnels {
		if _, existed := old[t.ID]; !existed {
			tag := t.ID + "." + t.Name
			a.lg.Info(fmt.Sprintf("隧道登记成功, 隧道: %s", tag))
			if t.PublicAddr != "" {
				a.lg.Info(fmt.Sprintf("启动 [%s] 隧道成功, 公网: %s -> 本地: %s", t.Type, t.PublicAddr, t.Local))
			} else {
				a.lg.Info(fmt.Sprintf("启动 [%s] 隧道成功, 本地: %s", t.Type, t.Local))
			}
		}
	}
	for id := range old {
		if _, ok := next[id]; !ok {
			a.lg.Info(fmt.Sprintf("隧道已停止, 隧道: %s", id))
		}
	}
}

func (a *Agent) dialMux(ctx context.Context, addr string, tlsCfg *tls.Config) (transport.MuxSession, error) {
	mode := strings.ToLower(strings.TrimSpace(a.opt.Transport))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(os.Getenv("NFR_TRANSPORT")))
	}
	if mode == "" {
		mode = "tcp"
	}

	dialQUICOnce := func(dctx context.Context) (transport.MuxSession, error) {
		qs, err := transport.DialQUIC(dctx, addr, tlsCfg.Clone())
		if err != nil {
			return nil, err
		}
		if !a.opt.CA {
			pin := transport.PinOf(qs.TLSConnectionState())
			if transport.FormatPin(pin) != transport.FormatPin(a.opt.Pin) {
				_ = qs.Close()
				return nil, fmt.Errorf("%w: 服务端证书指纹已变更，拒绝连接", errRejected)
			}
		}
		return qs, nil
	}

	dialTCPOnce := func(dctx context.Context) (transport.MuxSession, error) {
		dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
		raw, err := transport.DialTCPWithDNSFallback(dctx, dialer, addr)
		if err != nil {
			return nil, err
		}
		transport.TuneTCPConn(raw)
		tc := tls.Client(raw, tlsCfg.Clone())
		hctx, cancel := context.WithTimeout(dctx, 15*time.Second)
		err = tc.HandshakeContext(hctx)
		cancel()
		if err != nil {
			raw.Close()
			return nil, err
		}
		if !a.opt.CA {
			pin := transport.PinOf(tc.ConnectionState())
			if transport.FormatPin(pin) != transport.FormatPin(a.opt.Pin) {
				raw.Close()
				return nil, fmt.Errorf("%w: 服务端证书指纹已变更，拒绝连接", errRejected)
			}
		}
		ys, err := yamux.Client(tc, yamuxConfig())
		if err != nil {
			tc.Close()
			return nil, err
		}
		return transport.NewYamuxSession(ys), nil
	}

	switch mode {
	case "tcp":
		return dialTCPOnce(ctx)
	case "quic":
		qctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		sess, err := dialQUICOnce(qctx)
		if err != nil {
			return nil, fmt.Errorf("quic dial failed: %w", err)
		}
		return sess, nil
	default:
		// Happy-Eyeballs auto mode: start QUIC first with a 500ms head-start so
		// QUIC wins cleanly on healthy UDP networks without dialing TCP; if UDP
		// is blocked or slow, race TLS/TCP in parallel and keep whichever wins.
		type dialRes struct {
			sess transport.MuxSession
			err  error
		}
		qctx, qcancel := context.WithTimeout(ctx, 3500*time.Millisecond)
		qch := make(chan dialRes, 1)
		go func() {
			s, err := dialQUICOnce(qctx)
			qch <- dialRes{sess: s, err: err}
		}()

		headStart := time.NewTimer(500 * time.Millisecond)
		select {
		case r := <-qch:
			headStart.Stop()
			qcancel()
			if r.err == nil {
				return r.sess, nil
			}
			if errors.Is(r.err, errRejected) {
				return nil, r.err
			}
			a.lg.Debug("QUIC 建连未就绪，自动降级至 TLS/TCP", "addr", addr, "err", r.err)
			return dialTCPOnce(ctx)
		case <-headStart.C:
			// QUIC still in flight; kick off TLS/TCP fallback in parallel.
			tctx, tcancel := context.WithCancel(ctx)
			tch := make(chan dialRes, 1)
			go func() {
				s, err := dialTCPOnce(tctx)
				tch <- dialRes{sess: s, err: err}
			}()

			drainLoser := func(ch <-chan dialRes, cancel context.CancelFunc) {
				cancel()
				go func() {
					if r := <-ch; r.sess != nil {
						_ = r.sess.Close()
					}
				}()
			}

			var qErr, tErr error
			qDone, tDone := false, false
			for !qDone || !tDone {
				select {
				case r := <-qch:
					qDone = true
					if r.err == nil {
						drainLoser(tch, tcancel)
						qcancel()
						return r.sess, nil
					}
					qErr = r.err
					if errors.Is(r.err, errRejected) {
						drainLoser(tch, tcancel)
						qcancel()
						return nil, r.err
					}
				case r := <-tch:
					tDone = true
					if r.err == nil {
						drainLoser(qch, qcancel)
						tcancel()
						a.lg.Debug("QUIC 建连较慢或受限，已自动切换至 TLS/TCP", "addr", addr)
						return r.sess, nil
					}
					tErr = r.err
					if errors.Is(r.err, errRejected) {
						drainLoser(qch, qcancel)
						tcancel()
						return nil, r.err
					}
				case <-ctx.Done():
					drainLoser(qch, qcancel)
					drainLoser(tch, tcancel)
					return nil, ctx.Err()
				}
			}
			qcancel()
			tcancel()
			if tErr != nil {
				return nil, tErr
			}
			return nil, qErr
		case <-ctx.Done():
			headStart.Stop()
			qcancel()
			go func() {
				if r := <-qch; r.sess != nil {
					_ = r.sess.Close()
				}
			}()
			return nil, ctx.Err()
		}
	}
}

func (a *Agent) acceptLoop(ctx context.Context, sess transport.MuxSession) {
	for {
		conn, err := sess.Accept()
		if err != nil {
			return
		}
		go a.handleStream(ctx, conn)
	}
}

func (a *Agent) handleStream(ctx context.Context, st net.Conn) {
	defer st.Close()
	_ = st.SetReadDeadline(time.Now().Add(15 * time.Second))
	h, err := proto.ReadStreamHeader(st)
	if err != nil {
		return
	}
	_ = st.SetReadDeadline(time.Time{})
	a.mu.Lock()
	route, ok := a.routes[h.Tunnel]
	a.mu.Unlock()
	if !ok {
		a.lg.Warn("stream for unknown tunnel", "tunnel", h.Tunnel)
		return
	}
	target := route.local
	if h.Port > 0 {
		target = replaceHostPort(route.local, h.Port)
	}
	if route.kind == "udp" {
		a.serveUDPStream(st, h.Tunnel, target)
		return
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	hc, err := dialer.DialContext(ctx, "tcp", target)
	if err != nil {
		a.lg.Warn("cannot reach local service", "tunnel", h.Tunnel, "local", target, "err", err)
		a.reportDialFailed(h.Tunnel, target, err)
		return
	}
	transport.TuneTCPConn(hc)
	defer hc.Close()
	pipe(hc, st)
}

func pipe(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = transport.CopyBuffer(a, b)
		halfClose(a)
	}()
	go func() {
		defer wg.Done()
		_, _ = transport.CopyBuffer(b, a)
		halfClose(b)
	}()
	wg.Wait()
}

func halfClose(c net.Conn) {
	type closeWriter interface{ CloseWrite() error }
	if cw, ok := c.(closeWriter); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}

func yamuxConfig() *yamux.Config {
	return transport.YamuxConfig()
}
