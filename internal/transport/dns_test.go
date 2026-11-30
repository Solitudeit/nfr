package transport

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"
)

func TestParseDNSListAndResolvConf(t *testing.T) {
	got := parseDNSList("223.5.5.5, 1.1.1.1:5353; 2400:3200::1 [2606:4700:4700::1111]:53 223.5.5.5 bad-host")
	want := []string{
		"223.5.5.5:53",
		"1.1.1.1:5353",
		"[2400:3200::1]:53",
		"[2606:4700:4700::1111]:53",
	}
	if len(got) != len(want) {
		t.Fatalf("parseDNSList len=%d got=%v want=%v", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parseDNSList[%d]=%q want %q", i, got[i], want[i])
		}
	}

	rc := `
# comment
nameserver 127.0.0.1
nameserver ::1
nameserver 223.5.5.5 # alidns
nameserver 119.29.29.29
`
	nonLoop := parseResolvConf(strings.NewReader(rc), false)
	if len(nonLoop) != 2 || nonLoop[0] != "223.5.5.5:53" || nonLoop[1] != "119.29.29.29:53" {
		t.Fatalf("parseResolvConf(no loopback) = %v", nonLoop)
	}
	withLoop := parseResolvConf(strings.NewReader(rc), true)
	if len(withLoop) != 4 {
		t.Fatalf("parseResolvConf(with loopback) = %v", withLoop)
	}
}

// startMockDNSServer responds to any Type-A query with 198.51.100.42.
func startMockDNSServer(t *testing.T) (string, func()) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock dns: %v", err)
	}
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 12 {
				continue
			}
			// Find end of QNAME.
			qend := 12
			for qend < n && buf[qend] != 0 {
				qend += int(buf[qend]) + 1
			}
			if qend+5 > n {
				continue
			}
			qtype := binary.BigEndian.Uint16(buf[qend+1 : qend+3])
			question := buf[12 : qend+5]

			resp := make([]byte, 0, 12+len(question)+16)
			resp = append(resp, buf[0], buf[1]) // Transaction ID
			resp = append(resp, 0x81, 0x80)     // Standard query response, no error
			resp = append(resp, 0, 1)           // QDCOUNT = 1
			if qtype == 1 {                     // A record
				resp = append(resp, 0, 1) // ANCOUNT = 1
			} else {
				resp = append(resp, 0, 0) // ANCOUNT = 0 for AAAA
			}
			resp = append(resp, 0, 0, 0, 0) // NSCOUNT, ARCOUNT
			resp = append(resp, question...)
			if qtype == 1 {
				// Name pointer to offset 12, Type A, Class IN, TTL 60, RDLENGTH 4, IP 198.51.100.42
				resp = append(resp, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 198, 51, 100, 42)
			}
			_, _ = pc.WriteTo(resp, addr)
		}
	}()
	return pc.LocalAddr().String(), func() { _ = pc.Close() }
}

func TestLookupHostWithServersFailover(t *testing.T) {
	// Pick a closed local UDP port to simulate a dead [::1]:53 / 127.0.0.1:53 resolver.
	deadPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pick closed port: %v", err)
	}
	deadAddr := deadPC.LocalAddr().String()
	_ = deadPC.Close()

	goodAddr, stopMock := startMockDNSServer(t)
	defer stopMock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ips, err := lookupHostWithServers(ctx, "nfr.zlfrp.top", []string{deadAddr, goodAddr})
	if err != nil {
		t.Fatalf("lookupHostWithServers failover failed: %v", err)
	}
	found := false
	for _, ip := range ips {
		if ip.IP.String() == "198.51.100.42" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected 198.51.100.42 from mock DNS failover, got %v", ips)
	}
}
