// Package proto defines the wire format spoken between a control node and its
// edge agents: length prefixed JSON control frames on the control stream and a
// tiny JSON header in front of every tunnelled byte stream.
package proto

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Version is bumped whenever the frame set changes incompatibly.
const Version = 1

// ALPN is the TLS protocol identifier used on the control listener.
const ALPN = "nfr/1"

// Frame types.
const (
	TypeJoin      = "join"
	TypeHello     = "hello"
	TypeChallenge = "challenge"
	TypeAuth      = "auth"
	TypeWelcome   = "welcome"
	TypeConfig    = "config"
	TypeAck       = "ack"
	TypePing      = "ping"
	TypePong      = "pong"
	TypeError     = "error"
	// TypeDialFailed is sent by an agent when it could not reach the inner
	// address of a tunnel. Without it the server only sees a closed stream and
	// cannot tell a dead local service from a quiet connection.
	TypeDialFailed = "dial_failed"
	// TypeProbe asks an agent to actively test reachability of a tunnel's local
	// address without carrying user traffic.
	TypeProbe = "probe"
	// TypeProbeResult carries the outcome of one TypeProbe request back to the
	// control node.
	TypeProbeResult = "probe_result"
	// TypeKick instructs an agent to disconnect cleanly and stop reconnecting.
	TypeKick = "kick"
)

// Probe result statuses carried in Frame.Status for TypeProbeResult.
const (
	ProbeOK     = "ok"
	ProbeFailed = "failed"
	ProbeBusy   = "busy"
)

// MaxFrameSize bounds a single control frame.
const MaxFrameSize = 8 << 20

// Frame is the single envelope used by every control message; unused fields
// are omitted from the wire.
type Frame struct {
	Type    string `json:"t"`
	Proto   int    `json:"v,omitempty"`
	Node    string `json:"node,omitempty"`
	OS      string `json:"os,omitempty"`
	Arch    string `json:"arch,omitempty"`
	Version string `json:"ver,omitempty"`
	Nonce   []byte `json:"nonce,omitempty"`
	MAC     []byte `json:"mac,omitempty"`
	NodeID  string `json:"node_id,omitempty"`
	Token   string `json:"token,omitempty"`

	// Config carries the full desired state for one node.
	Revision uint64       `json:"rev,omitempty"`
	Tunnels  []TunnelSpec `json:"tunnels,omitempty"`
	// Proxies carries optional declarative tunnels declared in the client's
	// local config file (client.toml / client.yaml) during hello.
	// SyncProxies signals that the server should reconcile config-managed
	// tunnels for this node against Proxies (including removing deleted ones).
	Proxies     []ProxySpec `json:"proxies,omitempty"`
	SyncProxies bool        `json:"sync_proxies,omitempty"`

	Code          string `json:"code,omitempty"`
	Message       string `json:"msg,omitempty"`
	TS            int64  `json:"ts,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
	Status        string `json:"status,omitempty"`
	LatestVersion string `json:"latest_version,omitempty"`
}

// ProxySpec is a tunnel declared in a client config file and synced to the
// server when the client authenticates.
type ProxySpec struct {
	Name          string   `json:"name"`
	Type          string   `json:"type"` // tcp | udp | http
	Local         string   `json:"local"`
	RemotePort    int      `json:"remote_port,omitempty"`
	RemotePortEnd int      `json:"remote_port_end,omitempty"`
	Hosts         []string `json:"hosts,omitempty"`
	BandwidthKB   int      `json:"bandwidth_kb,omitempty"`
	QuotaMB       int64    `json:"quota_mb,omitempty"`
}

// TunnelSpec is the agent's view of one tunnel: where to dial locally.
type TunnelSpec struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Type          string `json:"type"` // tcp | http | udp
	Local         string `json:"local"`
	PublicAddr    string `json:"public_addr,omitempty"`
	RemotePortEnd int    `json:"remote_port_end,omitempty"`
}

// StreamHeader prefixes every proxied connection so the agent knows which
// local service to dial. Port overrides the destination local port when the
// tunnel maps a contiguous port range (0 means use TunnelSpec.Local as-is).
type StreamHeader struct {
	Tunnel string `json:"tunnel"`
	Remote string `json:"remote,omitempty"`
	Port   int    `json:"port,omitempty"`
}

var frameWriteBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 4096)
		return &b
	},
}

// WriteFrame writes one length prefixed frame in a single coalesced Write so
// yamux and TLS emit one record instead of two per control frame.
func WriteFrame(w io.Writer, f *Frame) error {
	body, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if len(body) > MaxFrameSize {
		return fmt.Errorf("frame too large: %d", len(body))
	}
	total := 4 + len(body)
	if total <= 4096 {
		bp := frameWriteBufPool.Get().(*[]byte)
		pkt := (*bp)[:total]
		binary.BigEndian.PutUint32(pkt[:4], uint32(len(body)))
		copy(pkt[4:], body)
		_, err = w.Write(pkt)
		frameWriteBufPool.Put(bp)
		return err
	}
	pkt := make([]byte, total)
	binary.BigEndian.PutUint32(pkt[:4], uint32(len(body)))
	copy(pkt[4:], body)
	_, err = w.Write(pkt)
	return err
}

// ReadFrame reads one length prefixed frame.
func ReadFrame(r io.Reader) (*Frame, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > MaxFrameSize {
		return nil, fmt.Errorf("frame too large: %d", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	var f Frame
	if err := json.Unmarshal(body, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

// WriteStreamHeader writes the 2 byte length prefixed tunnel header in a single
// coalesced Write, eliminating an extra yamux/TLS frame on every new stream.
func WriteStreamHeader(w io.Writer, h *StreamHeader) error {
	body, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if len(body) > 0xffff {
		return errors.New("stream header too large")
	}
	total := 2 + len(body)
	if total <= 256 {
		var stack [256]byte
		binary.BigEndian.PutUint16(stack[:2], uint16(len(body)))
		copy(stack[2:], body)
		_, err = w.Write(stack[:total])
		return err
	}
	pkt := make([]byte, total)
	binary.BigEndian.PutUint16(pkt[:2], uint16(len(body)))
	copy(pkt[2:], body)
	_, err = w.Write(pkt)
	return err
}

// ReadStreamHeader reads the 2 byte length prefixed tunnel header using a stack
// buffer fast path for normal headers (zero heap allocation per stream open).
func ReadStreamHeader(r io.Reader) (*StreamHeader, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(hdr[:]))
	var body []byte
	var stack [512]byte
	if n <= len(stack) {
		body = stack[:n]
	} else {
		body = make([]byte, n)
	}
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	var h StreamHeader
	if err := json.Unmarshal(body, &h); err != nil {
		return nil, err
	}
	return &h, nil
}

// WriteFrameReader is the read side counterpart used by streaming callers.
type WriteFrameReader struct{ r io.Reader }

// NewFrameReader wraps r.
func NewFrameReader(r io.Reader) *WriteFrameReader { return &WriteFrameReader{r: r} }

// Read reads the next frame.
func (f *WriteFrameReader) Read() (*Frame, error) { return ReadFrame(f.r) }
