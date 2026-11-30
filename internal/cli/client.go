package cli

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/solitudeit/nfr/internal/agent"
	"github.com/solitudeit/nfr/internal/config"
	"github.com/solitudeit/nfr/internal/log"
	"github.com/solitudeit/nfr/internal/proto"
	"github.com/solitudeit/nfr/internal/transport"
	"github.com/solitudeit/nfr/internal/version"
)

// clientUsage is the help text of nfrc.
const clientUsage = `%[1]s — NFR client (the side that lives inside your network)

  %[1]s -c <config>            connect with client.toml or client.yaml (foreground)
  %[1]s up <nfr1_token>        quick-start one panel tunnel without a config file
  %[1]s init                   generate a starter client.toml or client.yaml
  %[1]s verify -c <config>     validate TOML / YAML config syntax
  %[1]s status -c <config>     show the local configuration
  %[1]s join <server> <code>   (optional) one-time join code onboarding
  %[1]s version                print the build version

Config formats supported:

  .toml   e.g. client.toml (default: /etc/nfr/client.toml or ~/.config/nfr/client.toml)
  .yaml / .yml   e.g. client.yaml

Environment variables (Docker / zero-file startup):

  NFR_SERVER      server control address, e.g. 203.0.113.10:8443
  NFR_AUTH_TOKEN  shared auth_token matching server config
  NFR_NAME        node display name (default: hostname)
  NFR_PIN         server certificate SHA-256 fingerprint (required unless NFR_CA=true)
  NFR_CA          set "true" if server uses ACME / public CA cert
  NFR_DNS         optional custom DNS servers (e.g. 223.5.5.5:53,1.1.1.1:53)
  NFR_UP_TOKEN    one-click launch token (alternative to passing it on CLI)

Typical use:

  %[1]s up nfr1_...
  %[1]s -c client.toml
  %[1]s -c client.yaml

Documentation: https://github.com/Solitudeit/nfr
`

// RunClient is the entry point of the nfrc binary.
func RunClient(args []string) {
	transport.InstallDNSFallback()
	if len(args) > 0 {
		switch args[0] {
		case "up":
			cmdUp(args[1:])
			return
		case "init":
			cmdClientInit(args[1:])
			return
		case "join":
			cmdJoin(args[1:])
			return
		case "verify":
			cmdClientVerify(args[1:])
			return
		case "agent":
			// Accepted for compatibility with the old single binary and with
			// systemd units written against it.
			cmdAgent(args[1:])
			return
		case "status":
			cmdClientStatus(args[1:])
			return
		case "version", "-v", "--version":
			fmt.Printf("%s %s\n", Program, version.String())
			return
		case "help", "-h", "--help":
			fmt.Printf(clientUsage, Program)
			return
		default:
			if !strings.HasPrefix(args[0], "-") {
				fmt.Fprintf(os.Stderr, "%s: unknown command %q\n\n", Program, args[0])
				fmt.Printf(clientUsage, Program)
				os.Exit(2)
			}
		}
	}
	cmdAgent(args)
}

func cmdClientVerify(args []string) {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	cfgPath := fs.String("c", defaultAgentConfig(), "configuration file")
	_ = fs.Parse(args)

	cfg, existed, err := config.LoadAgent(*cfgPath)
	if err != nil {
		fatal("read config: %v", err)
	}
	if !existed {
		fatal("config file %s does not exist", *cfgPath)
	}
	cfg.ApplyEnv()
	if err := cfg.Validate(); err != nil {
		fatal("invalid config: %v", err)
	}
	fmt.Printf("%s: configuration %s syntax is ok (%d server(s))\n", Program, *cfgPath, len(cfg.EffectiveServers()))
}

func cmdUp(args []string) {
	fs := flag.NewFlagSet("up", flag.ExitOnError)
	srvAddr := fs.String("s", "", "server control address (explicit flag mode)")
	token := fs.String("k", "", "shared auth_token (explicit flag mode)")
	tunnelID := fs.String("t", "", "panel tunnel ID (explicit flag mode)")
	pin := fs.String("pin", "", "server certificate SHA-256 fingerprint")
	ca := fs.Bool("ca", false, "verify server using system CA roots (ACME / public cert)")
	logLevel := fs.String("log-level", "info", "log level (debug|info|warn|error)")
	logFile := fs.String("log-file", "", "optional log file path")
	_ = fs.Parse(args)

	var spec config.LaunchSpec
	switch {
	case fs.NArg() >= 1:
		var err error
		spec, err = config.DecodeLaunchToken(fs.Arg(0))
		if err != nil {
			fatal("解析一键启动令牌失败: %v", err)
		}
	case strings.TrimSpace(*srvAddr) != "" || strings.TrimSpace(*tunnelID) != "":
		spec = config.LaunchSpec{
			ServerAddr: strings.TrimSpace(*srvAddr),
			AuthToken:  strings.TrimSpace(*token),
			TunnelID:   strings.TrimSpace(*tunnelID),
			Pin:        strings.TrimSpace(*pin),
			CA:         *ca,
		}
	case strings.TrimSpace(os.Getenv("NFR_UP_TOKEN")) != "":
		var err error
		spec, err = config.DecodeLaunchToken(os.Getenv("NFR_UP_TOKEN"))
		if err != nil {
			fatal("解析 NFR_UP_TOKEN 失败: %v", err)
		}
	default:
		fatal("usage: %s up <nfr1_token>\n       %s up -s <server> -k <auth_token> -t <tunnel_id> --pin <sha256>", Program, Program)
	}

	cfg := spec.AgentConfig()
	cfg.LogLevel = *logLevel
	cfg.LogFile = *logFile
	if err := cfg.Validate(); err != nil {
		fatal("无效的启动参数: %v", err)
	}
	lg := log.NewClient(cfg.LogLevel, cfg.LogFile)
	lg.Info(fmt.Sprintf("启动 NFR 客户端, 模式: 一键启动 (隧道 %s)", spec.TunnelID))
	runAgents(cfg, lg)
}

func cmdAgent(args []string) {
	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	cfgPath := fs.String("c", defaultAgentConfig(), "configuration file (.toml or .yaml)")
	_ = fs.Parse(args)

	cfg, existed, err := config.LoadAgent(*cfgPath)
	if err != nil {
		fatal("read config: %v", err)
	}
	cfg.ApplyEnv()
	if len(cfg.EffectiveServers()) == 0 {
		envSrv := strings.TrimSpace(os.Getenv("NFR_SERVER"))
		envCode := strings.TrimSpace(os.Getenv("NFR_CODE"))
		if envSrv != "" && envCode != "" {
			envName := strings.TrimSpace(os.Getenv("NFR_NAME"))
			if envName == "" {
				envName = defaultNodeName()
			}
			cfg = performJoin(*cfgPath, envSrv, envCode, envName)
			cfg.ApplyEnv()
		} else if !existed {
			fatal("config file %s not found\n\n  Create client.toml or client.yaml with server_addr and auth_token, then run:\n    %s -c client.toml\n    %s -c client.yaml", *cfgPath, Program, Program)
		} else {
			fatal("no server configured in %s; set server_addr and auth_token", *cfgPath)
		}
	}
	if err := cfg.Validate(); err != nil {
		fatal("invalid config: %v", err)
	}
	lg := log.NewClient(cfg.LogLevel, cfg.LogFile)
	cfgLabel := filepath.Base(*cfgPath)
	if cfgLabel == "" || cfgLabel == "." {
		cfgLabel = *cfgPath
	}
	lg.Info(fmt.Sprintf("启动 NFR 客户端, 配置: %s", cfgLabel))
	runAgentsWithReload(*cfgPath, cfg, lg)
}

type wellKnown struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Control string `json:"control"`
	Pin     string `json:"pin"`
	// Verify is "pin" for self-signed or operator supplied certificates and
	// "ca" when the server issues certificates through ACME.
	Verify string `json:"verify"`
}

func cmdJoin(args []string) {
	fs := flag.NewFlagSet("join", flag.ExitOnError)
	cfgPath := fs.String("c", defaultAgentConfig(), "configuration file")
	name := fs.String("name", "", "name shown in the console")
	noStart := fs.Bool("no-start", false, "save the configuration but do not start the agent")
	_ = fs.Parse(args)
	if fs.NArg() < 2 {
		fatal("usage: %s join <server> <code>", Program)
	}
	serverArg := fs.Arg(0)
	code := strings.ToUpper(strings.TrimSpace(fs.Arg(1)))
	if *name == "" {
		*name = defaultNodeName()
	}

	cfg := performJoin(*cfgPath, serverArg, code, *name)
	cfg.ApplyEnv()

	if *noStart {
		printJoinSummaryNoStart(*cfgPath)
		return
	}

	lg := log.New(cfg.LogLevel, cfg.LogFile)
	fmt.Print("\n  Keeping it connected; press Ctrl-C to stop.\n\n")
	runAgents(cfg, lg)
}

func performJoin(cfgPath, serverArg, code, name string) config.Agent {
	code = strings.ToUpper(strings.TrimSpace(code))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	base := strings.TrimSpace(serverArg)
	if strings.HasPrefix(strings.ToLower(base), "http://") {
		base = "https://" + base[len("http://"):]
	} else if !strings.Contains(base, "://") {
		base = "https://" + base
	}
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(strings.ToLower(base), "/nfr") {
		base = base[:len(base)-4]
	}
	base = strings.TrimRight(base, "/")

	wk, observedPin, err := discover(ctx, base)
	if err != nil {
		fatal("cannot reach %s: %v\n\nCheck that the address is right and port 443 (or the given port) is open.", base, err)
	}
	if wk.Pin != "" && observedPin != "" && !samePin(wk.Pin, observedPin) {
		fmt.Fprintf(os.Stderr, "warning: the advertised fingerprint %s does not match the certificate %s\n",
			transport.FormatPin(wk.Pin), transport.FormatPin(observedPin))
	}
	control := resolveControl(serverArg, wk.Control)
	caMode := wk.Verify == "ca"
	if caMode {
		observedPin = ""
	}

	welcome, err := joinOverTLS(ctx, control, observedPin, caMode, code, name)
	if err != nil {
		fatal("join failed: %v", err)
	}

	cfg, _, err := config.LoadAgent(cfgPath)
	if err != nil {
		fatal("read config: %v", err)
	}
	entry := config.AgentServer{
		Addr:   control,
		NodeID: welcome.NodeID,
		Token:  welcome.Token,
		Name:   name,
		Pin:    observedPin,
		CA:     caMode,
	}
	replaced := false
	for i := range cfg.Servers {
		if cfg.Servers[i].Addr == control {
			cfg.Servers[i] = entry
			replaced = true
		}
	}
	if !replaced {
		cfg.Servers = append(cfg.Servers, entry)
	}
	if err := cfg.Save(cfgPath); err != nil {
		fatal("save config: %v", err)
	}

	printJoinSummary(name, welcome.NodeID, control, cfgPath, certLabel(caMode, observedPin))
	return cfg
}

// printJoinSummary reports what join just saved. The restart command is part
// of the message because it is the handle the operator needs later: the join
// code is spent once redeemed, so a reboot goes through this config file.
func printJoinSummary(nodeName, nodeID, server, cfgPath, cert string) {
	fmt.Printf(`
  Connected "%s" as node %s
  ─────────────────────────────
  Server   %s
  Config   %s
  Cert     %s
  Restart  %s -c %s
`, nodeName, nodeID, server, cfgPath, cert, Program, cfgPath)
}

// printJoinSummaryNoStart is the --no-start tail: it repeats the restart
// command because that is also the systemd ExecStart and the post-reboot one.
func printJoinSummaryNoStart(cfgPath string) {
	fmt.Printf(`
  Configuration saved and nothing started yet. Bring the client up from it
  whenever you like — after a reboot, a dropped link or a manual Ctrl-C:

    %s -c %s
`, Program, cfgPath)
}

// runAgentsWithReload runs all configured agents and supports live config reload
// on SIGHUP (e.g. `systemctl reload nfr-agent`). If the reloaded file has a
// syntax or validation error, the running agents stay up uninterrupted.
func runAgentsWithReload(cfgPath string, cfg config.Agent, lg *slog.Logger) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	reloadCh, stopReload := notifyReload()
	defer stopReload()

	runAgentsReloadLoop(ctx, reloadCh, cfgPath, cfg, lg, runAgentsContext)
}

func runAgentsReloadLoop(
	ctx context.Context,
	reloadCh <-chan os.Signal,
	cfgPath string,
	cfg config.Agent,
	lg *slog.Logger,
	runFn func(context.Context, config.Agent, *slog.Logger),
) {
	for {
		runCtx, runCancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func(c config.Agent) {
			defer close(done)
			runFn(runCtx, c, lg)
		}(cfg)

		reloaded := false
		for !reloaded {
			select {
			case <-ctx.Done():
				runCancel()
				<-done
				return
			case <-done:
				runCancel()
				return
			case <-reloadCh:
				next, _, err := config.LoadAgent(cfgPath)
				if err != nil {
					lg.Error("reload failed: cannot parse config, keeping current session", "path", cfgPath, "err", err)
					continue
				}
				next.ApplyEnv()
				if err := next.Validate(); err != nil {
					lg.Error("reload failed: invalid config, keeping current session", "path", cfgPath, "err", err)
					continue
				}
				lg.Info("reloading client configuration", "path", cfgPath, "servers", len(next.EffectiveServers()))
				runCancel()
				<-done
				cfg = next
				reloaded = true
			}
		}
	}
}

// runAgents keeps one connection per configured server until the process is
// asked to stop.
func runAgents(cfg config.Agent, lg *slog.Logger) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runAgentsContext(ctx, cfg, lg)
}

func runAgentsContext(ctx context.Context, cfg config.Agent, lg *slog.Logger) {
	servers := cfg.EffectiveServers()
	var wg sync.WaitGroup
	for _, s := range servers {
		name := s.Name
		if name == "" {
			name = defaultNodeName()
		}
		var proxies []proto.ProxySpec
		for _, p := range s.Proxies {
			typ := strings.ToLower(strings.TrimSpace(p.Type))
			if typ == "" {
				typ = "tcp"
			}
			proxies = append(proxies, proto.ProxySpec{
				Name:          strings.TrimSpace(p.Name),
				Type:          typ,
				Local:         p.EffectiveLocal(),
				RemotePort:    p.RemotePort,
				RemotePortEnd: p.RemotePortEnd,
				Hosts:         p.Hosts,
				BandwidthKB:   p.BandwidthKB,
				QuotaMB:       p.QuotaMB,
			})
		}
		trMode := strings.TrimSpace(s.Transport)
		if trMode == "" {
			trMode = strings.TrimSpace(cfg.Transport)
		}
		a := agent.New(agent.Options{
			Addr:      s.Addr,
			AuthToken: s.AuthToken,
			Name:      name,
			Proxies:   proxies,
			Token:     s.Token,
			NodeID:    s.NodeID,
			Pin:       s.Pin,
			CA:        s.CA,
			Transport: trMode,
			Logger:    lg,
		})
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.Run(ctx)
		}()
	}
	wg.Wait()
}

// discover fetches /.well-known/nfr and records the certificate fingerprint
// actually presented, so the caller can pin the real key.
func discover(ctx context.Context, base string) (wellKnown, string, error) {
	var wk wellKnown
	host, _, err := net.SplitHostPort(strings.TrimPrefix(strings.TrimPrefix(base, "https://"), "http://"))
	if err != nil {
		host = strings.TrimPrefix(strings.TrimPrefix(base, "https://"), "http://")
	}
	client := &http.Client{
		Timeout: 12 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: transport.DiscoveryWebClientConfig(host),
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/.well-known/nfr", nil)
	if err != nil {
		return wk, "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return wk, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return wk, "", fmt.Errorf("server answered %s", resp.Status)
	}
	if resp.TLS == nil {
		return wk, "", errors.New("the endpoint is not using TLS")
	}
	pin := transport.PinOf(*resp.TLS)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return wk, pin, err
	}
	if err := json.Unmarshal(body, &wk); err != nil {
		return wk, pin, fmt.Errorf("unexpected response: %w", err)
	}
	return wk, pin, nil
}

func certLabel(caMode bool, pin string) string {
	if caMode {
		return "public CA (verified by the system trust store)"
	}
	return transport.FormatPin(pin)
}

// joinOverTLS opens the join stream against the advertised control address.
func joinOverTLS(ctx context.Context, addr, pin string, caMode bool, code, name string) (proto.Frame, error) {
	var out proto.Frame
	dialer := &net.Dialer{Timeout: 12 * time.Second}
	raw, err := transport.DialTCPWithDNSFallback(ctx, dialer, addr)
	if err != nil {
		return out, err
	}
	host, _, _ := net.SplitHostPort(addr)
	tlsCfg := transport.ClientConfig(host, pin)
	if caMode {
		tlsCfg = transport.PublicClientConfig(host)
	}
	tc := tls.Client(raw, tlsCfg)
	hctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := tc.HandshakeContext(hctx); err != nil {
		raw.Close()
		return out, err
	}
	sess, err := yamux.Client(tc, yamuxClientConfig())
	if err != nil {
		tc.Close()
		return out, err
	}
	defer sess.Close()
	stream, err := sess.Open()
	if err != nil {
		return out, err
	}
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(15 * time.Second))
	if err := proto.WriteFrame(stream, &proto.Frame{
		Type:    proto.TypeJoin,
		Code:    code,
		Node:    name,
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
		Version: version.String(),
	}); err != nil {
		return out, err
	}
	f, err := proto.ReadFrame(stream)
	if err != nil {
		return out, err
	}
	if f.Type == proto.TypeError {
		return out, errors.New(f.Message)
	}
	if f.Type != proto.TypeWelcome || f.Token == "" {
		return out, fmt.Errorf("unexpected reply %q", f.Type)
	}
	return *f, nil
}

// resolveControl combines what the operator typed with what the server
// advertises. The host always comes from the operator — they know how this
// machine reaches the server (LAN name, tunnel, public IP) and the advertised
// one may be a wildcard, a loopback address or a domain that does not resolve
// from here. The port comes from the advertisement when the operator omitted
// it, so `nfrc join nfr.example.com <code>` still lands on the right port.
func resolveControl(serverArg, control string) string {
	typed := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(serverArg, "https://"), "http://"), "/")
	host, port, err := net.SplitHostPort(typed)
	if err != nil {
		host, port = typed, ""
	}
	if host == "" {
		host = "127.0.0.1"
	}
	if port == "" {
		if _, p, err := net.SplitHostPort(control); err == nil {
			port = p
		} else if strings.HasPrefix(control, ":") {
			port = strings.TrimPrefix(control, ":")
		}
	}
	if port == "" {
		port = "8443"
	}
	return net.JoinHostPort(host, port)
}

// cmdClientStatus prints the local client configuration.
func cmdClientStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	cfgPath := fs.String("c", defaultAgentConfig(), "configuration file")
	_ = fs.Parse(args)

	fmt.Println(Program, version.String())
	fmt.Println()
	if cfg, ok, err := config.LoadAgent(*cfgPath); err == nil && ok {
		fmt.Printf("config      %s\n", *cfgPath)
		servers := cfg.EffectiveServers()
		if len(servers) == 0 {
			fmt.Printf("  no servers configured in %s\n", *cfgPath)
		}
		for _, s := range servers {
			mode := "auth_token"
			id := s.Name
			if s.NodeID != "" {
				mode = "node token"
				id = s.NodeID
			}
			if id == "" {
				id = defaultNodeName()
			}
			fmt.Printf("  %-28s node %-12s (%s, %d proxies)\n", s.Addr, id, mode, len(s.Proxies))
		}
	} else {
		fmt.Printf("config      %s (missing)\n", *cfgPath)
	}
}
