package remote

import (
	"net"
	"net/netip"
	"time"

	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
)

// hostNet gives pion exactly the addresses this device may offer. Pion never
// lists interfaces itself: that fails on Android, and it would offer virtual
// and VPN addresses to the other side.
type hostNet struct {
	stdnet.Net
	hosts []netip.Prefix
	wrap  func(transport.UDPConn) transport.UDPConn // tests break the network here
}

func (h *hostNet) Interfaces() ([]*transport.Interface, error) {
	i := transport.NewInterface(net.Interface{Index: 1, MTU: 1500, Name: "host", Flags: net.FlagUp})
	for _, p := range h.hosts {
		i.AddAddress(&net.IPNet{IP: p.Addr().AsSlice(), Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen())})
	}
	return []*transport.Interface{i}, nil
}

func (h *hostNet) ListenUDP(network string, at *net.UDPAddr) (transport.UDPConn, error) {
	c, err := net.ListenUDP(network, at)
	if err != nil {
		return nil, err
	}
	// Room for a burst while the reader is busy. The system may allow less.
	_ = c.SetReadBuffer(2 << 20)
	_ = c.SetWriteBuffer(2 << 20)
	if h.wrap != nil {
		return h.wrap(c), nil
	}
	return c, nil
}

// packetConn lets QUIC use a connected pair as if it were a socket.
type packetConn struct {
	conn net.Conn
	done <-chan struct{}
}

func (p packetConn) ReadFrom(b []byte) (int, net.Addr, error) {
	n, err := p.conn.Read(b)
	return n, peerAddr{}, err
}

// WriteTo drops what cannot be sent right now, as a network would. QUIC sends
// it again.
func (p packetConn) WriteTo(b []byte, _ net.Addr) (int, error) {
	if _, err := p.conn.Write(b); err != nil {
		select {
		case <-p.done:
			return 0, net.ErrClosed
		default:
		}
	}
	return len(b), nil
}
func (p packetConn) Close() error                       { return p.conn.Close() }
func (p packetConn) LocalAddr() net.Addr                { return peerAddr{} }
func (p packetConn) SetDeadline(t time.Time) error      { return p.conn.SetDeadline(t) }
func (p packetConn) SetReadDeadline(t time.Time) error  { return p.conn.SetReadDeadline(t) }
func (p packetConn) SetWriteDeadline(t time.Time) error { return p.conn.SetWriteDeadline(t) }

// The sockets below were already given large buffers.
func (p packetConn) SetReadBuffer(int) error  { return nil }
func (p packetConn) SetWriteBuffer(int) error { return nil }

// peerAddr stands for the paired device, whatever address it has right now.
type peerAddr struct{}

func (peerAddr) Network() string { return "internet" }
func (peerAddr) String() string  { return "internet" }
