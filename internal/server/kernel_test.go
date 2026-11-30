package server

import (
	"context"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/solitudeit/nfr/internal/agent"
	"github.com/solitudeit/nfr/internal/api"
	"github.com/solitudeit/nfr/internal/config"
	"github.com/solitudeit/nfr/internal/log"
	"github.com/solitudeit/nfr/internal/store"
)

func TestKernelRouteTableAtomicLookup(t *testing.T) {
	s, _ := newTestServer(t, nil)
	now := time.Now().UTC()
	if err := s.st.Update(func(st *store.State) error {
		st.Users = append(st.Users, store.User{
			ID:        "u-disabled",
			Username:  "blocked",
			Role:      store.RoleUser,
			Disabled:  true,
			CreatedAt: now,
			UpdatedAt: now,
		})
		st.Tunnels = []store.Tunnel{
			{ID: "t-tcp", Name: "ssh", NodeID: "n1", Type: store.TunnelTCP, Local: "127.0.0.1:22", RemotePort: 23001, Enabled: true, CreatedAt: now, UpdatedAt: now},
			{ID: "t-udp", Name: "wg", NodeID: "n1", Type: store.TunnelUDP, Local: "127.0.0.1:51820", RemotePort: 23002, Enabled: true, CreatedAt: now, UpdatedAt: now},
			{ID: "t-http", Name: "web", NodeID: "n1", Type: store.TunnelHTTP, Local: "127.0.0.1:8080", Hosts: []string{"App.Example.COM"}, Enabled: true, CreatedAt: now, UpdatedAt: now},
			{ID: "t-off", Name: "off", NodeID: "n1", Type: store.TunnelTCP, Local: "127.0.0.1:80", RemotePort: 23003, Enabled: false, CreatedAt: now, UpdatedAt: now},
			{ID: "t-user-off", OwnerID: "u-disabled", Name: "uoff", NodeID: "n1", Type: store.TunnelHTTP, Local: "127.0.0.1:8081", Hosts: []string{"blocked.example.com"}, Enabled: true, CreatedAt: now, UpdatedAt: now},
		}
		return nil
	}); err != nil {
		t.Fatalf("seed state: %v", err)
	}
	s.reconcile()
	defer s.shutdown()

	if s.routes.Load() == nil {
		t.Fatal("expected atomic routeTable to be populated after reconcile()")
	}
	if tun, ok, _ := s.tunnelByPort(23001); !ok || tun.ID != "t-tcp" {
		t.Fatalf("tunnelByPort(23001) = (%+v, %v), want t-tcp", tun, ok)
	}
	if _, ok, _ := s.tunnelByPort(23003); ok {
		t.Fatal("disabled TCP tunnel should not be in atomic routeTable")
	}
	if tun, ok := s.tunnelUDPByPort(23002); !ok || tun.ID != "t-udp" {
		t.Fatalf("tunnelUDPByPort(23002) = (%+v, %v), want t-udp", tun, ok)
	}
	if tun, ok := s.findHTTPTunnel("app.example.com"); !ok || tun.ID != "t-http" {
		t.Fatalf("findHTTPTunnel(app.example.com) = (%+v, %v), want t-http", tun, ok)
	}
	if _, ok := s.findHTTPTunnel("blocked.example.com"); ok {
		t.Fatal("disabled user's HTTP tunnel should not be in atomic routeTable")
	}
}

func TestKernelRecordRTTAndLegacySecondsGuard(t *testing.T) {
	s, node := seedProbeServer(t)
	now := time.Now().UTC()
	if err := s.st.Update(func(st *store.State) error {
		st.Tunnels = []store.Tunnel{
			{ID: "t1", Name: "web", NodeID: node.ID, Type: store.TunnelTCP, Local: "127.0.0.1:8080", RemotePort: 23010, Enabled: true, CreatedAt: now, UpdatedAt: now},
		}
		return nil
	}); err != nil {
		t.Fatalf("seed tunnel: %v", err)
	}
	sess := makeFakeSession(node.ID)
	s.setSession(node.ID, sess)
	defer sess.close()

	// Legacy Unix-second timestamp must be ignored safely.
	sess.recordRTT(time.Now().Unix())
	if got := sess.rttMs.Load(); got != 0 {
		t.Fatalf("legacy second timestamp produced rttMs=%d, want 0", got)
	}

	// Out-of-range future or ancient timestamps must be ignored.
	sess.recordRTT(time.Now().Add(5 * time.Second).UnixMilli())
	sess.recordRTT(time.Now().Add(-2 * time.Minute).UnixMilli())
	if got := sess.rttMs.Load(); got != 0 {
		t.Fatalf("invalid timestamps produced rttMs=%d, want 0", got)
	}

	// Valid millisecond Ping/Pong updates EWMA and surfaces in Nodes() & Tunnels().
	sess.recordRTT(time.Now().Add(-24 * time.Millisecond).UnixMilli())
	first := sess.rttMs.Load()
	if first < 20 || first > 200 {
		t.Fatalf("unexpected initial rttMs=%d", first)
	}
	sess.recordRTT(time.Now().Add(-40 * time.Millisecond).UnixMilli())
	smoothed := sess.rttMs.Load()
	if smoothed <= 0 {
		t.Fatalf("unexpected smoothed rttMs=%d", smoothed)
	}

	nodes := s.Nodes()
	if len(nodes) != 1 || nodes[0].LatencyMs != smoothed {
		t.Fatalf("Nodes()[0].LatencyMs = %+v, want %d", nodes, smoothed)
	}
	tunnels := s.Tunnels()
	if len(tunnels) != 1 || tunnels[0].LatencyMs != smoothed {
		t.Fatalf("Tunnels()[0].LatencyMs = %+v, want %d", tunnels, smoothed)
	}
}

func TestKernelActiveTCPConnTeardownOnDisableAndLiveRTT(t *testing.T) {
	// Start a local echo TCP backend that holds connections open until closed.
	backendLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen backend: %v", err)
	}
	defer backendLn.Close()
	go func() {
		for {
			c, err := backendLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	s, _ := newTestServer(t, func(c *config.Server) {
		c.ControlListen = "127.0.0.1:0"
		c.PortRange = [2]int{20000, 60000}
	})
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- s.Run(ctx) }()
	defer func() {
		cancel()
		<-runDone
	}()

	// Wait for control listener.
	var ctlAddr string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		if s.ctlLn != nil {
			ctlAddr = s.ctlLn.Addr().String()
		}
		s.mu.Unlock()
		if ctlAddr != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ctlAddr == "" {
		t.Fatal("control listener did not start")
	}

	// Pick a free public port inside configured range.
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pick free port: %v", err)
	}
	pubPort := probeLn.Addr().(*net.TCPAddr).Port
	_ = probeLn.Close()
	_ = s.st.Update(func(st *store.State) error {
		st.Settings.PortRange = [2]int{1024, 65535}
		return nil
	})

	// Create panel-owned standalone TCP tunnel.
	en := true
	tun, err := s.CreateStandaloneTunnel(api.TunnelRequest{
		Name:       "live-echo",
		Type:       store.TunnelTCP,
		Local:      backendLn.Addr().String(),
		RemotePort: pubPort,
		Enabled:    &en,
	})
	if err != nil {
		t.Fatalf("CreateStandaloneTunnel: %v", err)
	}

	// Connect real agent targeting this per-tunnel node ("t-" + tun.ID).
	ag := agent.New(agent.Options{
		Addr:      ctlAddr,
		AuthToken: s.AuthToken(),
		Name:      "t-" + tun.ID,
		Pin:       s.Pin(),
		Logger:    log.New("error", ""),
	})
	agCtx, agCancel := context.WithCancel(ctx)
	agDone := make(chan struct{})
	go func() {
		defer close(agDone)
		ag.Run(agCtx)
	}()
	defer func() {
		agCancel()
		<-agDone
	}()

	// Wait until tunnel is online AND initial Ping/Pong populates LatencyMs > 0.
	var liveRTT int64
	waitDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(waitDeadline) {
		tuns := s.Tunnels()
		if len(tuns) == 1 && tuns[0].Online && tuns[0].LatencyMs > 0 {
			liveRTT = tuns[0].LatencyMs
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if liveRTT <= 0 {
		t.Fatalf("expected live Ping/Pong LatencyMs > 0 on connect, got tunnels=%+v", s.Tunnels())
	}

	// Open a long-lived TCP connection through the public tunnel port.
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(pubPort)), 2*time.Second)
	if err != nil {
		t.Fatalf("dial public tunnel port %d: %v", pubPort, err)
	}
	defer conn.Close()

	// Verify round-trip echo works before disable.
	if _, err := conn.Write([]byte("hello")); err != nil {
		t.Fatalf("write echo: %v", err)
	}
	buf := make([]byte, 5)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "hello" {
		t.Fatalf("echo read = (%q, %v), want hello", string(buf), err)
	}

	// Disable the tunnel: active connection MUST be torn down immediately!
	disabled := false
	if _, err := s.UpdateTunnel(tun.ID, api.TunnelRequest{
		Name:       tun.Name,
		NodeID:     s.Tunnels()[0].NodeID,
		Type:       store.TunnelTCP,
		Local:      tun.Local,
		RemotePort: pubPort,
		Enabled:    &disabled,
	}); err != nil {
		t.Fatalf("disable tunnel: %v", err)
	}

	// Next read on the previously open connection must return EOF / error immediately.
	_ = conn.SetReadDeadline(time.Now().Add(1 * time.Second))
	var one [1]byte
	if _, err := conn.Read(one[:]); err == nil {
		t.Fatal("expected active TCP connection to be closed immediately after disabling tunnel")
	}
}

func TestKernelInterruptibleLimiterAndFastQuotaWatchdog(t *testing.T) {
	// 1. Interruptible token bucket unblocks immediately when closed.
	lim := newTunnelLimit(1) // 1 KB/s
	lim.up.take(1024)        // drain initial 1s burst
	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		lim.up.take(4096) // would sleep ~4s without cancelation
		done <- time.Since(start)
	}()
	time.Sleep(25 * time.Millisecond)
	lim.close()
	elapsed := <-done
	if elapsed > 400*time.Millisecond {
		t.Fatalf("closed token bucket took %v to unblock, want immediate cancel", elapsed)
	}

	// 2. Pre-resolved lock-free limiter in routeTable + fast in-memory quota watchdog.
	s, _ := newTestServer(t, nil)
	now := time.Now().UTC()
	if err := s.st.Update(func(st *store.State) error {
		st.Tunnels = []store.Tunnel{
			{
				ID:          "t-quota",
				Name:        "metered-fast",
				NodeID:      "n1",
				Type:        store.TunnelTCP,
				Local:       "127.0.0.1:8080",
				RemotePort:  23099,
				Enabled:     true,
				BandwidthKB: 128,
				QuotaMB:     1,
				UsageMonth:  now.Format("2006-01"),
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("seed tunnel: %v", err)
	}
	s.reconcile()
	defer s.shutdown()

	rt := s.routes.Load()
	if rt == nil || rt.limitsByTunnel["t-quota"] == nil || rt.limitsByTunnel["t-quota"].rateKB != 128 {
		t.Fatalf("expected pre-resolved 128 KB/s limiter in atomic routeTable, got %+v", rt)
	}

	// Under quota: checkQuotaFast must leave tunnel enabled.
	s.met.AddBytes("t-quota", 256<<10, 256<<10) // 512 KiB < 1 MiB
	s.checkQuotaFast()
	if tun, ok, _ := s.tunnelByPort(23099); !ok || !tun.Enabled {
		t.Fatalf("under-quota tunnel was unexpectedly paused: %+v", tun)
	}

	// Cross 1 MiB quota in memory: checkQuotaFast must immediately pause and remove from routeTable.
	s.met.AddBytes("t-quota", 512<<10, 512<<10) // total 1.5 MiB > 1 MiB
	s.checkQuotaFast()
	if _, ok, _ := s.tunnelByPort(23099); ok {
		t.Fatal("over-quota tunnel should be immediately removed from atomic routeTable by checkQuotaFast")
	}
	snap := s.st.Snapshot()
	tun, ok := snap.TunnelByID("t-quota")
	if !ok || tun.Enabled || !tun.QuotaPaused {
		t.Fatalf("expected QuotaPaused=true Enabled=false after checkQuotaFast, got %+v", tun)
	}
}
