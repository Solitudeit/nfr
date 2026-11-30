package server

import (
	"fmt"
	"net"
	"time"

	"github.com/solitudeit/nfr/internal/api"
	"github.com/solitudeit/nfr/internal/auth"
	"github.com/solitudeit/nfr/internal/store"
)

// leaseTTL is how long a reserved port (or port range) survives while a form is filled in.
const leaseTTL = 10 * time.Minute

// AllocatePort reserves a single free remote port for ten minutes.
func (s *Server) AllocatePort(tunnelID, network string) (api.AllocateResponse, error) {
	return s.AllocatePortRange(tunnelID, network, 1)
}

// AllocatePortRange reserves a contiguous range of `count` free remote ports
// (1..store.MaxPortRangeSpan) in the requested network space ("tcp" or "udp").
func (s *Server) AllocatePortRange(tunnelID, network string, count int) (api.AllocateResponse, error) {
	if network != "udp" {
		network = "tcp"
	}
	if count <= 0 {
		count = 1
	}
	if count > store.MaxPortRangeSpan {
		return api.AllocateResponse{}, errBad("count", fmt.Sprintf("单条端口范围隧道最多支持 %d 个端口", store.MaxPortRangeSpan))
	}
	sysPorts := s.systemPorts(network)
	var out api.AllocateResponse
	err := s.st.Update(func(st *store.State) error {
		now := time.Now().UTC()
		st.PruneLeases(now)
		start, end, err := pickPortRange(st, tunnelID, network, count, sysPorts)
		if err != nil {
			return err
		}
		portEnd := 0
		if end > start {
			portEnd = end
		}
		lease := store.Lease{
			ID:        store.NewID(),
			Port:      start,
			PortEnd:   portEnd,
			Network:   network,
			TunnelID:  tunnelID,
			ExpiresAt: now.Add(leaseTTL),
		}
		st.Leases = append(st.Leases, lease)
		out = api.AllocateResponse{
			Port:      start,
			PortEnd:   portEnd,
			LeaseID:   lease.ID,
			ExpiresAt: lease.ExpiresAt,
		}
		return nil
	})
	return out, err
}

// pickPort scans the configured range for a single free port.
func pickPort(st *store.State, excludeTunnel, network string, sysPorts map[int]bool) (int, error) {
	start, _, err := pickPortRange(st, excludeTunnel, network, 1, sysPorts)
	return start, err
}

// pickPortRange scans st.Settings.PortRange for `count` contiguous ports that
// are free in store, leases, system ports, and bindable on the host OS.
func pickPortRange(st *store.State, excludeTunnel, network string, count int, sysPorts map[int]bool) (int, int, error) {
	if count <= 0 {
		count = 1
	}
	lo, hi := st.Settings.PortRange[0], st.Settings.PortRange[1]
	if lo <= 0 || hi < lo {
		lo, hi = 20000, 29999
	}
	if hi-lo+1 < count {
		return 0, 0, errConflict("port_range_exhausted", fmt.Sprintf("可用端口区间 %d-%d 不足以分配 %d 个连续端口", lo, hi, count))
	}
	taken := make(map[int]bool, len(st.Tunnels)*2+len(st.Leases)+len(sysPorts))
	for p := range sysPorts {
		taken[p] = true
	}
	for _, t := range st.Tunnels {
		if t.ID != excludeTunnel && t.RemotePort > 0 && store.TunnelNetwork(t.Type) == network {
			for p := t.RemotePort; p <= t.PortEnd(); p++ {
				taken[p] = true
			}
		}
	}
	for _, l := range st.Leases {
		netKind := l.Network
		if netKind == "" {
			netKind = "tcp"
		}
		if netKind == network {
			for p := l.Port; p <= l.EndPort(); p++ {
				taken[p] = true
			}
		}
	}

	// Start somewhere random so concurrent requests spread out across the range.
	maxStart := hi - count + 1
	candidates := maxStart - lo + 1
	offset := int(auth.RandomBytes(1)[0]) % candidates
	for i := 0; i < candidates; i++ {
		s := lo + (offset+i)%candidates
		ok := true
		for p := s; p < s+count; p++ {
			if taken[p] {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		// Verify host OS bindability for every port in the contiguous span.
		for p := s; p < s+count; p++ {
			if !canListen(network, p) {
				taken[p] = true
				ok = false
				break
			}
		}
		if ok {
			return s, s + count - 1, nil
		}
	}
	if count == 1 {
		return 0, 0, errConflict("port_range_exhausted", fmt.Sprintf("no free port in range %d-%d", lo, hi))
	}
	return 0, 0, errConflict("port_range_exhausted", fmt.Sprintf("区间 %d-%d 内找不到 %d 个连续空闲端口", lo, hi, count))
}

// canListen reports whether a wildcard bind on port succeeds right now.
func canListen(network string, port int) bool {
	if network == "udp" {
		c, err := net.ListenPacket("udp", fmt.Sprintf(":%d", port))
		if err != nil {
			return false
		}
		c.Close()
		return true
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

// consumeLease validates and removes a single-port or range reservation.
func consumeLease(st *store.State, leaseID string, portStart, portEnd int, tunnelID, network string) error {
	if leaseID == "" {
		return nil
	}
	if portEnd <= 0 {
		portEnd = portStart
	}
	now := time.Now().UTC()
	for i := range st.Leases {
		l := st.Leases[i]
		if l.ID != leaseID {
			continue
		}
		if now.After(l.ExpiresAt) {
			return errConflict("lease_expired", "the reserved port expired, request a new one")
		}
		if l.Port != portStart || l.EndPort() != portEnd {
			// Allow expanding/shrinking a range lease that still overlaps the
			// same reserved block (e.g. user allocated 10 ports then entered
			// 12 local ports), while still rejecting disjoint port mismatches.
			overlapsRange := portEnd > portStart && l.EndPort() > l.Port && !(portEnd < l.Port || portStart > l.EndPort())
			if !overlapsRange {
				return errConflict("lease_mismatch", "the reserved port does not match the requested port")
			}
		}
		if netKind := l.Network; netKind != "" && netKind != network {
			return errConflict("lease_mismatch", "the reserved port belongs to the other protocol, request a new one")
		}
		if l.TunnelID != "" && l.TunnelID != tunnelID {
			return errConflict("lease_mismatch", "the reserved port belongs to another tunnel")
		}
		st.Leases = append(st.Leases[:i], st.Leases[i+1:]...)
		return nil
	}
	return errConflict("lease_missing", "the reserved port is unknown or already used")
}
