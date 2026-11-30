package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/quic-go/quic-go"
)

// Transport names exposed to logs, API, and console.
const (
	TransportTCP  = "tcp"
	TransportQUIC = "quic"
)

// ErrDatagramsUnsupported is returned when SendDatagram/ReceiveDatagram is
// called on a TCP/yamux session or a QUIC peer without datagram support.
var ErrDatagramsUnsupported = errors.New("datagrams unsupported on this transport")

// MuxSession abstracts stream multiplexing and optional unreliable datagrams
// across both QUIC (UDP) and yamux (TLS/TCP).
type MuxSession interface {
	Open() (net.Conn, error)
	Accept() (net.Conn, error)
	Close() error
	Transport() string
	RemoteAddr() net.Addr
	SupportsDatagrams() bool
	SendDatagram(payload []byte) error
	ReceiveDatagram(ctx context.Context) ([]byte, error)
}

// YamuxSession adapts *yamux.Session to MuxSession.
type YamuxSession struct {
	sess *yamux.Session
}

// NewYamuxSession wraps a yamux session.
func NewYamuxSession(sess *yamux.Session) *YamuxSession {
	return &YamuxSession{sess: sess}
}

func (y *YamuxSession) Open() (net.Conn, error)                         { return y.sess.Open() }
func (y *YamuxSession) Accept() (net.Conn, error)                       { return y.sess.Accept() }
func (y *YamuxSession) Close() error                                    { return y.sess.Close() }
func (y *YamuxSession) Transport() string                               { return TransportTCP }
func (y *YamuxSession) RemoteAddr() net.Addr                            { return y.sess.RemoteAddr() }
func (y *YamuxSession) SupportsDatagrams() bool                         { return false }
func (y *YamuxSession) SendDatagram([]byte) error                       { return ErrDatagramsUnsupported }
func (y *YamuxSession) ReceiveDatagram(context.Context) ([]byte, error) { return nil, ErrDatagramsUnsupported }

// QUICConfig returns tuned QUIC transport parameters shared by nfrs and nfrc.
func QUICConfig() *quic.Config {
	return &quic.Config{
		EnableDatagrams:                true,
		KeepAlivePeriod:                15 * time.Second,
		MaxIdleTimeout:                 45 * time.Second,
		MaxIncomingStreams:             4096,
		MaxIncomingUniStreams:          -1,
		InitialStreamReceiveWindow:     4 << 20,
		MaxStreamReceiveWindow:         16 << 20,
		InitialConnectionReceiveWindow: 8 << 20,
		MaxConnectionReceiveWindow:     32 << 20,
	}
}

// QUICSession adapts *quic.Conn to MuxSession, optionally owning an underlying
// client *quic.Transport + UDP socket that are closed when the session ends.
type QUICSession struct {
	conn      *quic.Conn
	tr        *quic.Transport
	udpConn   *net.UDPConn
	closeOnce sync.Once
}

// NewQUICSession wraps a QUIC connection. Client callers pass tr & udpConn so
// closing the session releases the local UDP socket cleanly; server callers
// pass nil because the shared listener owns the socket.
func NewQUICSession(conn *quic.Conn, tr *quic.Transport, udpConn *net.UDPConn) *QUICSession {
	return &QUICSession{conn: conn, tr: tr, udpConn: udpConn}
}

func (q *QUICSession) Open() (net.Conn, error) {
	ctx, cancel := context.WithTimeout(q.conn.Context(), 15*time.Second)
	defer cancel()
	st, err := q.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	return &quicStreamConn{stream: st, conn: q.conn}, nil
}

func (q *QUICSession) Accept() (net.Conn, error) {
	st, err := q.conn.AcceptStream(q.conn.Context())
	if err != nil {
		return nil, err
	}
	return &quicStreamConn{stream: st, conn: q.conn}, nil
}

func (q *QUICSession) Close() error {
	var err error
	q.closeOnce.Do(func() {
		err = q.conn.CloseWithError(0, "closed")
		if q.tr != nil {
			_ = q.tr.Close()
		}
		if q.udpConn != nil {
			_ = q.udpConn.Close()
		}
	})
	return err
}

func (q *QUICSession) Transport() string    { return TransportQUIC }
func (q *QUICSession) RemoteAddr() net.Addr { return q.conn.RemoteAddr() }

func (q *QUICSession) SupportsDatagrams() bool {
	cs := q.conn.ConnectionState()
	return cs.SupportsDatagrams.Local && cs.SupportsDatagrams.Remote
}

func (q *QUICSession) SendDatagram(p []byte) error {
	return q.conn.SendDatagram(p)
}

func (q *QUICSession) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	return q.conn.ReceiveDatagram(ctx)
}

// ConnectionState exposes the peer TLS state for certificate pin verification.
func (q *QUICSession) TLSConnectionState() tls.ConnectionState {
	return q.conn.ConnectionState().TLS
}

// IsDatagramTooLarge reports whether err indicates a QUIC datagram exceeded
// the current path MTU and should fall back to a reliable stream.
func IsDatagramTooLarge(err error) bool {
	var dtl *quic.DatagramTooLargeError
	return errors.As(err, &dtl)
}

// quicStreamConn adapts *quic.Stream into a full net.Conn with half-close support.
type quicStreamConn struct {
	stream *quic.Stream
	conn   *quic.Conn
}

func (c *quicStreamConn) Read(p []byte) (int, error)         { return c.stream.Read(p) }
func (c *quicStreamConn) Write(p []byte) (int, error)        { return c.stream.Write(p) }
func (c *quicStreamConn) LocalAddr() net.Addr                { return c.conn.LocalAddr() }
func (c *quicStreamConn) RemoteAddr() net.Addr               { return c.conn.RemoteAddr() }
func (c *quicStreamConn) SetDeadline(t time.Time) error      { return c.stream.SetDeadline(t) }
func (c *quicStreamConn) SetReadDeadline(t time.Time) error  { return c.stream.SetReadDeadline(t) }
func (c *quicStreamConn) SetWriteDeadline(t time.Time) error { return c.stream.SetWriteDeadline(t) }

// CloseWrite sends a QUIC stream FIN while letting the read half drain cleanly.
func (c *quicStreamConn) CloseWrite() error {
	return c.stream.Close()
}

// Close aborts the read side and closes the write side so active teardowns
// immediately unblock readers.
func (c *quicStreamConn) Close() error {
	c.stream.CancelRead(0)
	return c.stream.Close()
}

// ListenQUIC binds a tuned UDP socket on addr and starts a QUIC listener.
func ListenQUIC(addr string, tlsCfg *tls.Config) (*quic.Listener, *quic.Transport, *net.UDPConn, error) {
	uaddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, nil, nil, err
	}
	pc, err := net.ListenUDP("udp", uaddr)
	if err != nil {
		return nil, nil, nil, err
	}
	TuneUDPConn(pc)
	tr := &quic.Transport{Conn: pc}
	ln, err := tr.Listen(tlsCfg, QUICConfig())
	if err != nil {
		_ = tr.Close()
		_ = pc.Close()
		return nil, nil, nil, err
	}
	return ln, tr, pc, nil
}

// DialQUIC connects to a QUIC server on addr over a tuned UDP socket.
func DialQUIC(ctx context.Context, addr string, tlsCfg *tls.Config) (*QUICSession, error) {
	uaddr, err := ResolveUDPAddrContext(ctx, addr)
	if err != nil {
		return nil, err
	}
	network := "udp4"
	if uaddr.IP != nil && uaddr.IP.To4() == nil {
		network = "udp6"
	}
	pc, err := net.ListenUDP(network, &net.UDPAddr{})
	if err != nil {
		return nil, err
	}
	TuneUDPConn(pc)
	tr := &quic.Transport{Conn: pc}
	conn, err := tr.Dial(ctx, uaddr, tlsCfg, QUICConfig())
	if err != nil {
		_ = tr.Close()
		_ = pc.Close()
		return nil, err
	}
	return NewQUICSession(conn, tr, pc), nil
}
