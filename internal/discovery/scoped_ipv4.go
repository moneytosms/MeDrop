//go:build (linux && !android) || darwin

package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sort"
	"sync"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
)

func scopedPacketConn(conn *net.UDPConn, nic *net.Interface) (*ipv4.PacketConn, error) {
	p := ipv4.NewPacketConn(conn)
	if p.SetControlMessage(ipv4.FlagInterface|ipv4.FlagTTL|ipv4.FlagDst, true) != nil ||
		p.SetMulticastInterface(nic) != nil || p.SetMulticastTTL(255) != nil || p.SetTTL(255) != nil {
		return nil, errors.New("strict scoped discovery socket options unavailable")
	}
	return p, nil
}

// ValidateScopedDiscovery runs before any peer listener is bound.
func ValidateScopedDiscovery(endpoint, iface string) error {
	_, err := selectScopedInterface(endpoint, iface)
	return err
}

// StartScopedDiscovery advertises and browses only after an explicit operator
// startup flag, with an exact private IPv4 listener already bound. No discovered
// address is probed, persisted or used to pick a route.
func StartScopedDiscovery(ctx context.Context, label, endpoint, iface string) (*ScopedDiscovery, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	scope, err := selectScopedInterface(endpoint, iface)
	if err != nil {
		return nil, err
	}
	zone, err := scopedZone(label, endpoint)
	if err != nil {
		return nil, err
	}
	nic, err := net.InterfaceByIndex(scope.index)
	if err != nil {
		return nil, err
	}
	udp, err := net.ListenMulticastUDP("udp4", nic, &net.UDPAddr{IP: net.IP(scopedGroup.AsSlice()), Port: 5353})
	if err != nil {
		return nil, errors.New("could not open selected multicast interface")
	}
	p, err := scopedPacketConn(udp, nic)
	if err != nil {
		udp.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &ScopedDiscovery{status: ScopedStatus{Enabled: true, Interface: iface, Advertising: true, Candidates: []Candidate{}}}
	var wg sync.WaitGroup
	var once sync.Once
	s.stop = func() { once.Do(func() { cancel(); udp.Close(); wg.Wait() }) }
	valid := func() bool {
		current, err := selectScopedInterface(endpoint, iface)
		return err == nil && current == scope
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer cancel()
		defer udp.Close()
		defer func() { s.mu.Lock(); s.status.Advertising = false; s.status.Candidates = nil; s.mu.Unlock() }()
		buf := make([]byte, scopedPacketLimit+1)
		window := time.Now()
		nextCheck := window
		count, reads := 0, 0
		for ctx.Err() == nil {
			// A lost or changed interface is fail-closed, not a request to
			// advertise via the OS default. Requires explicit restart.
			now := time.Now()
			if !now.Before(nextCheck) {
				if !valid() {
					return
				}
				nextCheck = now.Add(time.Second)
			}
			_ = udp.SetReadDeadline(nextCheck)
			n, cm, addr, err := p.ReadFrom(buf)
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					continue
				}
				return
			}
			now = time.Now()
			if now.Sub(window) >= time.Second {
				window, count, reads = now, 0, 0
			}
			reads++
			if reads > 256 {
				// Bound even invalid packet processing under local multicast floods.
				select {
				case <-ctx.Done():
					return
				case <-time.After(window.Add(time.Second).Sub(now)):
					continue
				}
			}
			from, ok := addr.(*net.UDPAddr)
			if !ok || !scope.acceptPacket(cm, from, scopedGroup) {
				continue
			}
			if count >= 16 {
				continue
			}
			count++
			if !valid() {
				return
			}
			reply := scopedResponse(buf[:n], zone, from.Port)
			if len(reply) == 0 {
				continue
			}
			_ = udp.SetWriteDeadline(time.Now().Add(250 * time.Millisecond))
			_, err = p.WriteTo(reply, &ipv4.ControlMessage{IfIndex: scope.index, Src: net.IP(scope.addr.AsSlice())}, from)
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		for ctx.Err() == nil {
			if !valid() {
				cancel()
				return
			}
			rows, err := browseScopedIPv4(ctx, scope, nic)
			s.mu.Lock()
			if err == nil && ctx.Err() == nil {
				now := time.Now()
				s.status.LastScan = &now
				s.status.Candidates = rows
			} else {
				s.status.LastScan = nil
				s.status.Candidates = nil
			}
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return s, nil
}

func browseScopedIPv4(ctx context.Context, scope scopedInterface, nic *net.Interface) ([]Candidate, error) {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IP(scope.addr.AsSlice()), Port: 0})
	if err != nil {
		return nil, err
	}
	defer udp.Close()
	p, err := scopedPacketConn(udp, nic)
	if err != nil {
		return nil, err
	}
	query := new(dns.Msg)
	query.SetQuestion(scopedService, dns.TypePTR)
	query.RecursionDesired = false
	query.Question[0].Qclass |= 0x8000
	raw, err := query.Pack()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(1200 * time.Millisecond)
	_ = udp.SetDeadline(deadline)
	if _, err = p.WriteTo(raw, &ipv4.ControlMessage{IfIndex: scope.index, Src: net.IP(scope.addr.AsSlice())}, &net.UDPAddr{IP: net.IP(scopedGroup.AsSlice()), Port: 5353}); err != nil {
		return nil, err
	}
	found := map[string]Candidate{}
	buf := make([]byte, scopedPacketLimit+1)
	for ctx.Err() == nil && len(found) < scopedCandidateLimit && time.Now().Before(deadline) {
		n, cm, a, e := p.ReadFrom(buf)
		if e != nil {
			if ne, ok := e.(net.Error); ok && ne.Timeout() {
				break
			}
			return nil, e
		}
		src, ok := a.(*net.UDPAddr)
		if !ok || src.Port != 5353 || !scope.acceptPacket(cm, src, scope.addr) {
			continue
		}
		ip, _ := netip.AddrFromSlice(src.IP)
		if c, ok := parseScopedResponse(buf[:n], query.Id, ip.Unmap()); ok {
			if _, seen := found[c.Address]; !seen {
				found[c.Address] = c
			}
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	rows := make([]Candidate, 0, len(found))
	for _, c := range found {
		rows = append(rows, c)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Address < rows[j].Address })
	return rows, nil
}
