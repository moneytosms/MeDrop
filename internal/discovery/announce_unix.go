//go:build linux || darwin

package discovery

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"syscall"

	"golang.org/x/net/ipv4"
	"golang.org/x/sys/unix"
)

type unixAnnounceTransport struct {
	conn *net.UDPConn
	pc   *ipv4.PacketConn
}

func openAnnounceTransport(port int, allowLoopback bool) (AnnounceTransport, error) {
	bindIP := "0.0.0.0"
	if allowLoopback {
		bindIP = "127.0.0.1"
	}
	lc := net.ListenConfig{
		Control: func(_, _ string, rc syscall.RawConn) error {
			var setErr error
			if err := rc.Control(func(fd uintptr) {
				_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1)
				_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
				setErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_BROADCAST, 1)
			}); err != nil {
				return err
			}
			return setErr
		},
	}
	raw, err := lc.ListenPacket(context.Background(), "udp4", net.JoinHostPort(bindIP, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	conn, ok := raw.(*net.UDPConn)
	if !ok {
		raw.Close()
		return nil, net.InvalidAddrError("expected udp4 socket")
	}
	pc := ipv4.NewPacketConn(conn)
	if err := pc.SetControlMessage(ipv4.FlagInterface|ipv4.FlagTTL|ipv4.FlagDst, true); err != nil {
		conn.Close()
		return nil, err
	}
	_ = pc.SetMulticastTTL(255)
	_ = pc.SetTTL(255)
	if !allowLoopback {
		_ = pc.SetMulticastLoopback(false)
	}
	return &unixAnnounceTransport{conn: conn, pc: pc}, nil
}

func (t *unixAnnounceTransport) ReadFrom(buf []byte) (int, netip.AddrPort, AnnouncePacketMeta, error) {
	n, cm, addr, err := t.pc.ReadFrom(buf)
	if err != nil {
		return 0, netip.AddrPort{}, AnnouncePacketMeta{}, err
	}
	udpAddr, ok := addr.(*net.UDPAddr)
	if !ok {
		return 0, netip.AddrPort{}, AnnouncePacketMeta{}, net.InvalidAddrError("non-udp peer")
	}
	ip, ok := netip.AddrFromSlice(udpAddr.IP)
	if !ok {
		return 0, netip.AddrPort{}, AnnouncePacketMeta{}, net.InvalidAddrError("invalid peer ip")
	}
	meta := AnnouncePacketMeta{}
	if cm != nil {
		meta.HasMeta = true
		meta.IfIndex = cm.IfIndex
		meta.TTL = cm.TTL
		if dst, dok := netip.AddrFromSlice(cm.Dst); dok {
			meta.Dst = dst.Unmap()
		}
	}
	return n, netip.AddrPortFrom(ip.Unmap(), uint16(udpAddr.Port)), meta, nil
}

func (t *unixAnnounceTransport) WriteTo(p []byte, to netip.AddrPort, ifIndex int, src netip.Addr) error {
	var cm *ipv4.ControlMessage
	if ifIndex > 0 || src.IsValid() {
		cm = &ipv4.ControlMessage{IfIndex: ifIndex}
		if src.IsValid() {
			cm.Src = net.IP(src.Unmap().AsSlice())
		}
	}
	_, err := t.pc.WriteTo(p, cm, net.UDPAddrFromAddrPort(to))
	return err
}

func lookupMulticastInterface(ifIndex int, name string) *net.Interface {
	if ifIndex > 0 {
		if nic, err := net.InterfaceByIndex(ifIndex); err == nil && nic != nil {
			return nic
		}
		// Recent Android restricts net.InterfaceByName/ByIndex; fall back to
		// the host-supplied index and name for IP_ADD_MEMBERSHIP/DROP.
		return &net.Interface{Index: ifIndex, Name: name}
	}
	if name != "" {
		if nic, err := net.InterfaceByName(name); err == nil && nic != nil {
			return nic
		}
	}
	return nil
}

func (t *unixAnnounceTransport) JoinGroup(ifIndex int, name string, group netip.Addr) error {
	nic := lookupMulticastInterface(ifIndex, name)
	if nic == nil {
		return net.InvalidAddrError("multicast interface unavailable")
	}
	return t.pc.JoinGroup(nic, &net.UDPAddr{IP: net.IP(group.Unmap().AsSlice())})
}

func (t *unixAnnounceTransport) LeaveGroup(ifIndex int, name string, group netip.Addr) error {
	nic := lookupMulticastInterface(ifIndex, name)
	if nic == nil {
		return net.InvalidAddrError("multicast interface unavailable")
	}
	return t.pc.LeaveGroup(nic, &net.UDPAddr{IP: net.IP(group.Unmap().AsSlice())})
}

func (t *unixAnnounceTransport) Close() error {
	return t.conn.Close()
}
