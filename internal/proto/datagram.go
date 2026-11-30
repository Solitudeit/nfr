package proto

import (
	"encoding/binary"
	"errors"
)

// DatagramVersion identifies the compact binary QUIC UDP datagram envelope.
const DatagramVersion byte = 1

// MaxQUICDatagramPayload is the conservative UDP payload cap sent via RFC 9221
// QUIC unreliable datagrams; larger datagrams transparently fall back to the
// reliable stream path so jumbo UDP payloads still succeed.
const MaxQUICDatagramPayload = 1150

// UDPDatagram is one decoded unreliable UDP packet carried over QUIC datagrams.
type UDPDatagram struct {
	TunnelID   string
	TargetPort uint16 // 0 = use tunnel's configured local port; >0 = mapped local port
	FlowID     uint32 // visitor flow identifier scoped to the control session
	Payload    []byte
}

// EncodeUDPDatagram packs d into dst (growing dst if needed) using the wire
// layout: [version:1][tidLen:1][tid:tidLen][targetPort:2][flowID:4][payload].
func EncodeUDPDatagram(dst []byte, d UDPDatagram) ([]byte, error) {
	if len(d.TunnelID) == 0 || len(d.TunnelID) > 255 {
		return nil, errors.New("invalid datagram tunnel id")
	}
	hdrLen := 2 + len(d.TunnelID) + 2 + 4
	total := hdrLen + len(d.Payload)
	if cap(dst) < total {
		dst = make([]byte, total)
	} else {
		dst = dst[:total]
	}
	dst[0] = DatagramVersion
	dst[1] = byte(len(d.TunnelID))
	copy(dst[2:], d.TunnelID)
	off := 2 + len(d.TunnelID)
	binary.BigEndian.PutUint16(dst[off:off+2], d.TargetPort)
	binary.BigEndian.PutUint32(dst[off+2:off+6], d.FlowID)
	copy(dst[hdrLen:], d.Payload)
	return dst, nil
}

// DecodeUDPDatagram parses a binary QUIC UDP datagram without copying Payload.
func DecodeUDPDatagram(raw []byte) (UDPDatagram, error) {
	if len(raw) < 9 {
		return UDPDatagram{}, errors.New("datagram too short")
	}
	if raw[0] != DatagramVersion {
		return UDPDatagram{}, errors.New("unsupported datagram version")
	}
	tidLen := int(raw[1])
	hdrLen := 2 + tidLen + 6
	if tidLen == 0 || len(raw) < hdrLen {
		return UDPDatagram{}, errors.New("truncated datagram header")
	}
	off := 2 + tidLen
	return UDPDatagram{
		TunnelID:   string(raw[2:off]),
		TargetPort: binary.BigEndian.Uint16(raw[off : off+2]),
		FlowID:     binary.BigEndian.Uint32(raw[off+2 : off+6]),
		Payload:    raw[hdrLen:],
	}, nil
}
