//go:build !linux && !darwin

package discovery

import (
	"context"
	"net"
	"net/netip"
	"strconv"

	"golang.org/x/net/ipv4"
)

type otherAnnounceTransport struct {
	conn *net.UDPConn
	pc   *ipv4.PacketConn
}

func openAnnounceTransport(port int, allowLoopback bool) (AnnounceTransport, error) {
	bindIP := "0.0.0.0"
	if allowLoopback {
		bindIP = "127.0.0.1"
	}
	lc := net.ListenConfig{}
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
	_ = pc.SetMulticastTTL(255)
	_ = pc.SetTTL(255)
	if !allowLoopback {
		_ = pc.SetMulticastLoopback(false)
	}
	return &otherAnnounceTransport{conn: conn, pc: pc}, nil
}

func (t *otherAnnounceTransport) ReadFrom(buf []byte) (int, netip.AddrPort, AnnouncePacketMeta, error) {
	n, addr, err := t.conn.ReadFromUDP(buf)
	if err != nil {
		return 0, netip.AddrPort{}, AnnouncePacketMeta{}, err
	}
	ip, ok := netip.AddrFromSlice(addr.IP)
	if !ok {
		return 0, netip.AddrPort{}, AnnouncePacketMeta{}, net.InvalidAddrError("invalid peer ip")
	}
	return n, netip.AddrPortFrom(ip.Unmap(), uint16(addr.Port)), AnnouncePacketMeta{}, nil
}

func (t *otherAnnounceTransport) WriteTo(p []byte, to netip.AddrPort, _ int, _ netip.Addr) error {
	_, err := t.conn.WriteToUDP(p, net.UDPAddrFromAddrPort(to))
	return err
}

func lookupMulticastInterface(ifIndex int, name string) *net.Interface {
	if ifIndex > 0 {
		if nic, err := net.InterfaceByIndex(ifIndex); err == nil && nic != nil {
			return nic
		}
		return &net.Interface{Index: ifIndex, Name: name}
	}
	if name != "" {
		if nic, err := net.InterfaceByName(name); err == nil && nic != nil {
			return nic
		}
	}
	return nil
}

func (t *otherAnnounceTransport) JoinGroup(ifIndex int, name string, group netip.Addr) error {
	nic := lookupMulticastInterface(ifIndex, name)
	if nic == nil {
		return net.InvalidAddrError("multicast interface unavailable")
	}
	return t.pc.JoinGroup(nic, &net.UDPAddr{IP: net.IP(group.Unmap().AsSlice())})
}

func (t *otherAnnounceTransport) LeaveGroup(ifIndex int, name string, group netip.Addr) error {
	nic := lookupMulticastInterface(ifIndex, name)
	if nic == nil {
		return net.InvalidAddrError("multicast interface unavailable")
	}
	return t.pc.LeaveGroup(nic, &net.UDPAddr{IP: net.IP(group.Unmap().AsSlice())})
}

func (t *otherAnnounceTransport) Close() error {
	return t.conn.Close()
}
