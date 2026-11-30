package transport

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	dnsInstallOnce sync.Once
	defaultPubDNS  = []string{
		"223.5.5.5:53",
		"119.29.29.29:53",
		"1.1.1.1:53",
		"8.8.8.8:53",
	}
)

// InstallDNSFallback configures net.DefaultResolver for environments where Go's
// pure-Go resolver (CGO_ENABLED=0) cannot rely on /etc/resolv.conf — notably
// Android / Termux (which lacks /etc/resolv.conf and would otherwise fail with
// "lookup ... on [::1]:53: connection refused") or when NFR_DNS is set.
func InstallDNSFallback() {
	dnsInstallOnce.Do(func() {
		if envDNS := parseDNSList(os.Getenv("NFR_DNS")); len(envDNS) > 0 {
			net.DefaultResolver = newRotatingResolver(envDNS)
			return
		}
		if !needsDNSFallback() {
			return
		}
		servers := discoverFallbackDNS()
		if len(servers) > 0 {
			net.DefaultResolver = newRotatingResolver(servers)
		}
	})
}

// needsDNSFallback reports whether the current platform lacks a usable
// /etc/resolv.conf for Go's pure-Go resolver.
func needsDNSFallback() bool {
	if runtime.GOOS == "android" {
		return true
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return false
	}
	// On Linux (including Termux users running linux_arm64 binaries on Android),
	// check whether /etc/resolv.conf exists and contains at least one nameserver.
	servers, err := parseResolvConfFile("/etc/resolv.conf", true)
	return err != nil || len(servers) == 0
}

// discoverFallbackDNS collects usable upstream DNS servers in priority order:
// NFR_DNS -> Termux resolv.conf -> Android getprop net.dns* -> public DNS.
func discoverFallbackDNS() []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(list []string) {
		for _, s := range list {
			if _, ok := seen[s]; ok {
				continue
			}
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}

	add(parseDNSList(os.Getenv("NFR_DNS")))

	// Termux places resolv.conf under $PREFIX/etc/resolv.conf.
	if prefix := strings.TrimSpace(os.Getenv("PREFIX")); prefix != "" {
		if s, err := parseResolvConfFile(filepath.Join(prefix, "etc", "resolv.conf"), false); err == nil {
			add(s)
		}
	}
	if s, err := parseResolvConfFile("/data/data/com.termux/files/usr/etc/resolv.conf", false); err == nil {
		add(s)
	}

	// Android exposes active Wi-Fi / cellular DNS servers via getprop (no root required).
	if runtime.GOOS == "android" || hasGetprop() {
		add(readAndroidPropDNS())
	}

	add(defaultPubDNS)
	return out
}

func hasGetprop() bool {
	_, err := os.Stat("/system/bin/getprop")
	return err == nil
}

func readAndroidPropDNS() []string {
	var raw []string
	for i := 1; i <= 4; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		out, err := exec.CommandContext(ctx, "getprop", fmt.Sprintf("net.dns%d", i)).Output()
		cancel()
		if err != nil {
			continue
		}
		if v := strings.TrimSpace(string(out)); v != "" {
			raw = append(raw, v)
		}
	}
	return filterNonLoopbackDNS(parseDNSList(strings.Join(raw, ",")))
}

func parseResolvConfFile(path string, includeLoopback bool) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseResolvConf(f, includeLoopback), nil
}

func parseResolvConf(r interface{ Read([]byte) (int, error) }, includeLoopback bool) []string {
	var raw []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if idx := strings.IndexAny(line, "#;"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], "nameserver") {
			raw = append(raw, fields[1])
		}
	}
	parsed := parseDNSList(strings.Join(raw, ","))
	if includeLoopback {
		return parsed
	}
	return filterNonLoopbackDNS(parsed)
}

func parseDNSList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	var out []string
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		addr := normalizeDNSAddr(p)
		if addr == "" {
			continue
		}
		if _, ok := seen[addr]; ok {
			continue
		}
		seen[addr] = struct{}{}
		out = append(out, addr)
	}
	return out
}

func normalizeDNSAddr(s string) string {
	// Already host:port or [ipv6]:port?
	if h, p, err := net.SplitHostPort(s); err == nil {
		if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
			if port, err := strconv.Atoi(p); err == nil && port >= 1 && port <= 65535 {
				return net.JoinHostPort(ip.String(), p)
			}
		}
		return ""
	}
	// Bare IPv4 or IPv6 literal?
	clean := strings.Trim(s, "[]")
	if ip := net.ParseIP(clean); ip != nil {
		return net.JoinHostPort(ip.String(), "53")
	}
	return ""
}

func filterNonLoopbackDNS(addrs []string) []string {
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		h, _, err := net.SplitHostPort(a)
		if err != nil {
			continue
		}
		ip := net.ParseIP(strings.Trim(h, "[]"))
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
			continue
		}
		out = append(out, a)
	}
	return out
}

// newRotatingResolver builds a pure-Go net.Resolver that distributes DNS
// queries across servers, rotating automatically on retries so an unreachable
// first server quickly fails over to the next one.
func newRotatingResolver(servers []string) *net.Resolver {
	cp := append([]string(nil), servers...)
	var seq atomic.Uint64
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := &net.Dialer{Timeout: 3 * time.Second}
			n := uint64(len(cp))
			start := seq.Add(1) - 1
			var lastErr error
			for i := uint64(0); i < n; i++ {
				srv := cp[(start+i)%n]
				c, err := d.DialContext(ctx, network, srv)
				if err == nil {
					return c, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
}

// lookupHostWithServers tries each DNS server in order with bounded per-server
// timeouts so a blackholed or closed DNS server immediately fails over.
func lookupHostWithServers(ctx context.Context, host string, servers []string) ([]net.IPAddr, error) {
	if len(servers) == 0 {
		return nil, errors.New("no fallback DNS servers available")
	}
	var lastErr error
	for _, srv := range servers {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		r := &net.Resolver{
			PreferGo: true,
			Dial: func(dctx context.Context, network, _ string) (net.Conn, error) {
				d := &net.Dialer{Timeout: 2 * time.Second}
				return d.DialContext(dctx, network, srv)
			},
		}
		lctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		ips, err := r.LookupIPAddr(lctx, host)
		cancel()
		if err == nil && len(ips) > 0 {
			return ips, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("lookup %s: no addresses found", host)
	}
	return nil, lastErr
}

// isBrokenLocalDNSError reports whether err looks like a local stub resolver
// failure (e.g. missing /etc/resolv.conf falling back to [::1]:53 or dead
// 127.0.0.1:53 / 127.0.0.53:53) where public DNS fallback should rescue it.
func isBrokenLocalDNSError(err error) bool {
	if err == nil {
		return false
	}
	var dnsErr *net.DNSError
	if !errors.As(err, &dnsErr) {
		return false
	}
	if dnsErr.IsNotFound {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "[::1]:53") ||
		strings.Contains(msg, "127.0.0.1:53") ||
		strings.Contains(msg, "127.0.0.53:53")
}

// DialTCPWithDNSFallback dials a TCP host:port using dialer; if DNS lookup
// fails due to a missing/broken local stub resolver (such as Android/Termux or
// a container without /etc/resolv.conf), it transparently resolves host via
// fallback DNS servers and connects to the resolved IP.
func DialTCPWithDNSFallback(ctx context.Context, dialer *net.Dialer, addr string) (net.Conn, error) {
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err == nil || !isBrokenLocalDNSError(err) {
		return conn, err
	}
	host, port, splitErr := net.SplitHostPort(addr)
	if splitErr != nil || net.ParseIP(strings.Trim(host, "[]")) != nil {
		return nil, err
	}
	ips, rerr := lookupHostWithServers(ctx, host, discoverFallbackDNS())
	if rerr != nil || len(ips) == 0 {
		return nil, err
	}
	var lastDialErr error
	for _, ip := range ips {
		c, derr := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.IP.String(), port))
		if derr == nil {
			return c, nil
		}
		lastDialErr = derr
	}
	return nil, lastDialErr
}

// ResolveUDPAddrContext resolves a UDP host:port respecting ctx and applying
// automatic DNS fallback when the system stub resolver is unavailable.
func ResolveUDPAddrContext(ctx context.Context, addr string) (*net.UDPAddr, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return nil, fmt.Errorf("invalid udp port %q", portStr)
	}
	cleanHost := strings.Trim(host, "[]")
	if ip := net.ParseIP(cleanHost); ip != nil {
		return &net.UDPAddr{IP: ip, Port: port}, nil
	}
	if strings.EqualFold(cleanHost, "localhost") {
		return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}, nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, cleanHost)
	if err != nil && isBrokenLocalDNSError(err) {
		ips, err = lookupHostWithServers(ctx, cleanHost, discoverFallbackDNS())
	}
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("lookup %s: no IP addresses returned", cleanHost)
	}
	// Prefer IPv4 first when available (most consumer UDP/NAT paths are IPv4).
	chosen := ips[0]
	for _, candidate := range ips {
		if candidate.IP.To4() != nil {
			chosen = candidate
			break
		}
	}
	return &net.UDPAddr{IP: chosen.IP, Port: port, Zone: chosen.Zone}, nil
}
