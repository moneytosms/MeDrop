package localsend

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/ipv4"
)

// deviceStore keeps a bounded, expiring in-memory map of discovered LocalSend devices.
type deviceStore struct {
	mu       sync.Mutex
	ttl      time.Duration
	max      int
	devices  map[string]Device // by Device.ID
	byAddr   map[string]string // address -> Device.ID
	onChange func()
}

func newDeviceStore(ttl time.Duration, max int) *deviceStore {
	if ttl <= 0 {
		ttl = DefaultDeviceTTL
	}
	if max <= 0 {
		max = MaxDiscoveredDevices
	}
	return &deviceStore{
		ttl:     ttl,
		max:     max,
		devices: make(map[string]Device),
		byAddr:  make(map[string]string),
	}
}

func (s *deviceStore) upsert(dev Device, now time.Time) {
	if !strings.EqualFold(dev.Protocol, "https") || dev.ID == "" {
		return
	}
	if _, ok := NormalizeFingerprint(dev.Fingerprint); !ok {
		return
	}
	dev.LastSeen = now
	s.mu.Lock()
	pruned := s.pruneLocked(now)
	old, existed := s.devices[dev.ID]
	changed := pruned || !existed || old.Alias != dev.Alias || old.Address != dev.Address || old.DeviceType != dev.DeviceType || old.OS != dev.OS
	// Replace any older identity previously announced at the same host:port.
	if oldID, ok := s.byAddr[dev.Address]; ok && oldID != dev.ID {
		delete(s.devices, oldID)
		changed = true
	}
	// Cap entries per source IP so one flooding address cannot evict real devices.
	if !existed && dev.Addr.IsValid() {
		src := dev.Addr.Unmap()
		count := 0
		oldestID := ""
		var oldestAt time.Time
		for id, d := range s.devices {
			if d.Addr.Unmap() == src {
				count++
				if oldestID == "" || d.LastSeen.Before(oldestAt) {
					oldestID = id
					oldestAt = d.LastSeen
				}
			}
		}
		if count >= MaxDevicesPerAddr && oldestID != "" {
			if old, ok := s.devices[oldestID]; ok {
				delete(s.byAddr, old.Address)
			}
			delete(s.devices, oldestID)
			changed = true
		}
	}
	if !existed && len(s.devices) >= s.max {
		// Evict the oldest device.
		oldestID := ""
		var oldestAt time.Time
		for id, d := range s.devices {
			if oldestID == "" || d.LastSeen.Before(oldestAt) {
				oldestID = id
				oldestAt = d.LastSeen
			}
		}
		if oldestID != "" {
			if old, ok := s.devices[oldestID]; ok {
				delete(s.byAddr, old.Address)
			}
			delete(s.devices, oldestID)
			changed = true
		}
	}
	s.devices[dev.ID] = dev
	s.byAddr[dev.Address] = dev.ID
	cb := s.onChange
	s.mu.Unlock()
	if changed && cb != nil {
		cb()
	}
}

func (s *deviceStore) list(now time.Time) []Device {
	s.mu.Lock()
	pruned := s.pruneLocked(now)
	out := make([]Device, 0, len(s.devices))
	for _, d := range s.devices {
		out = append(out, d)
	}
	cb := s.onChange
	s.mu.Unlock()
	if pruned && cb != nil {
		cb()
	}
	sort.Slice(out, func(i, j int) bool {
		an, bn := strings.ToLower(out[i].Alias), strings.ToLower(out[j].Alias)
		if an != bn {
			return an < bn
		}
		return out[i].Address < out[j].Address
	})
	return out
}

func (s *deviceStore) get(id string, now time.Time) (Device, bool) {
	s.mu.Lock()
	pruned := s.pruneLocked(now)
	d, ok := s.devices[id]
	cb := s.onChange
	s.mu.Unlock()
	if pruned && cb != nil {
		cb()
	}
	return d, ok
}

func (s *deviceStore) pruneLocked(now time.Time) bool {
	removed := false
	for id, d := range s.devices {
		if now.Sub(d.LastSeen) > s.ttl {
			delete(s.byAddr, d.Address)
			delete(s.devices, id)
			removed = true
		}
	}
	return removed
}

// forget removes dev unless it was heard again in the meantime.
func (s *deviceStore) forget(dev Device) {
	s.mu.Lock()
	cur, ok := s.devices[dev.ID]
	gone := ok && cur.LastSeen.Equal(dev.LastSeen)
	if gone {
		delete(s.byAddr, cur.Address)
		delete(s.devices, dev.ID)
	}
	cb := s.onChange
	s.mu.Unlock()
	if gone && cb != nil {
		cb()
	}
}

func (s *deviceStore) prune(now time.Time) {
	s.mu.Lock()
	pruned := s.pruneLocked(now)
	cb := s.onChange
	s.mu.Unlock()
	if pruned && cb != nil {
		cb()
	}
}

func (s *deviceStore) count(now time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	return len(s.devices)
}

// parseAnnouncement validates an untrusted multicast UDP payload.
func parseAnnouncement(raw []byte, srcIP netip.Addr, selfFP string, allowLoopback bool) (Device, bool, bool) {
	if len(raw) == 0 || len(raw) > MaxMulticastBytes {
		return Device{}, false, false
	}
	if !IsAllowedPeerAddr(srcIP, allowLoopback) {
		return Device{}, false, false
	}
	var ann Announcement
	if err := json.Unmarshal(raw, &ann); err != nil {
		return Device{}, false, false
	}
	if ann.MeDrop || !isSupportedVersion(ann.Version) {
		return Device{}, false, false
	}
	// Plain HTTP peers are rejected for security (no TLS cert fingerprint).
	if !strings.EqualFold(ann.Protocol, "https") {
		return Device{}, false, false
	}
	fp, ok := NormalizeFingerprint(ann.Fingerprint)
	if !ok {
		return Device{}, false, false
	}
	normSelf, _ := NormalizeFingerprint(selfFP)
	if normSelf != "" && fp == normSelf {
		return Device{}, false, false
	}
	port := ann.Port
	if port <= 0 || port > 65535 {
		return Device{}, false, false
	}
	model := SanitizeModel(ann.DeviceModel)
	dev := Device{
		ID:          deviceIDFor(srcIP, port, fp),
		Alias:       SanitizeAlias(ann.Alias),
		Address:     FormatHostPort(srcIP, port),
		Addr:        srcIP.Unmap(),
		Port:        port,
		Protocol:    "https",
		DeviceType:  MapDeviceType(ann.DeviceType, model),
		OS:          MapOS(model),
		DeviceModel: model,
		Fingerprint: fp,
	}
	return dev, ann.Announce, true
}

func encodeAnnouncement(info DeviceInfo, port int, announce bool) ([]byte, error) {
	if port <= 0 || port > 65535 {
		port = DefaultPort
	}
	ann := Announcement{
		Alias:       SanitizeAlias(info.Alias),
		Version:     ProtocolVersion,
		DeviceModel: SanitizeModel(info.DeviceModel),
		DeviceType:  info.DeviceType,
		Fingerprint: info.Fingerprint,
		Port:        port,
		Protocol:    "https",
		Download:    false,
		Announce:    announce,
		MeDrop:      info.MeDrop,
	}
	return json.Marshal(ann)
}

func sendMulticastOnNet(netw Network, group netip.Addr, port int, payload []byte) error {
	if !netw.Addr.IsValid() || !netw.Addr.Unmap().Is4() || !group.Is4() {
		return errors.New("IPv4 network required for multicast")
	}
	var nic *net.Interface
	if netw.Interface != "" {
		var err error
		nic, err = net.InterfaceByName(netw.Interface)
		if err != nil {
			return err
		}
	}
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IP(netw.Addr.Unmap().AsSlice()), Port: 0})
	if err != nil {
		return err
	}
	defer udp.Close()
	p := ipv4.NewPacketConn(udp)
	if nic != nil {
		_ = p.SetMulticastInterface(nic)
	}
	_ = p.SetMulticastTTL(1)
	_ = udp.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	dst := &net.UDPAddr{IP: net.IP(group.AsSlice()), Port: port}
	var cm *ipv4.ControlMessage
	if nic != nil {
		cm = &ipv4.ControlMessage{IfIndex: nic.Index, Src: net.IP(netw.Addr.Unmap().AsSlice())}
	}
	_, err = p.WriteTo(payload, cm, dst)
	return err
}

func listenMulticastOnNet(netw Network, group netip.Addr, port int) (*net.UDPConn, *ipv4.PacketConn, *net.Interface, error) {
	if !netw.Addr.IsValid() || !netw.Addr.Unmap().Is4() || !group.Is4() {
		return nil, nil, nil, errors.New("IPv4 network required for multicast")
	}
	var nic *net.Interface
	if netw.Interface != "" {
		var err error
		nic, err = net.InterfaceByName(netw.Interface)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	dst := &net.UDPAddr{IP: net.IP(group.AsSlice()), Port: port}
	udp, err := net.ListenMulticastUDP("udp4", nic, dst)
	if err != nil {
		return nil, nil, nil, err
	}
	p := ipv4.NewPacketConn(udp)
	_ = p.SetControlMessage(ipv4.FlagInterface|ipv4.FlagDst, true)
	if nic != nil {
		_ = p.SetMulticastInterface(nic)
	}
	_ = p.SetMulticastTTL(1)
	return udp, p, nic, nil
}

// runMulticastLoop reads announcements on one interface and records/answers them.
func (svc *Service) runMulticastLoop(ctx context.Context, netw Network, udp *net.UDPConn, p *ipv4.PacketConn, nic *net.Interface) {
	defer udp.Close()
	buf := make([]byte, MaxMulticastBytes+1)
	replyRL := newIPRateLimiter(4, 10*time.Second)
	window := time.Now()
	reads := 0
	for ctx.Err() == nil {
		_ = udp.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, cm, addr, err := p.ReadFrom(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		now := time.Now()
		if now.Sub(window) >= time.Second {
			window, reads = now, 0
		}
		reads++
		if reads > 256 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second - now.Sub(window)):
				continue
			}
		}
		from, ok := addr.(*net.UDPAddr)
		if !ok {
			continue
		}
		srcIP, ok := netip.AddrFromSlice(from.IP)
		if !ok {
			continue
		}
		srcIP = srcIP.Unmap()
		if nic != nil && cm != nil && cm.IfIndex != 0 && cm.IfIndex != nic.Index {
			continue
		}
		if !svc.allowLoopback && netw.Prefix.IsValid() && !netw.Prefix.Contains(srcIP) {
			continue
		}
		if n > MaxMulticastBytes {
			continue
		}
		self := svc.selfInfo()
		dev, wantsReply, ok := parseAnnouncement(buf[:n], srcIP, self.Fingerprint, svc.allowLoopback)
		if !ok {
			continue
		}
		svc.devices.upsert(dev, now)
		if wantsReply && svc.canAnnounce() && replyRL.allow(srcIP, now) {
			go svc.answerAnnouncement(ctx, netw, dev, self)
		}
	}
}

func (svc *Service) answerAnnouncement(ctx context.Context, netw Network, target Device, self DeviceInfo) {
	if !svc.canAnnounce() {
		return
	}
	port := svc.listenPort(netw.Addr)
	self.Port = port
	// First try HTTPS /register (pinned to the announced cert fingerprint).
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	err := svc.client.Register(rctx, target, self)
	cancel()
	if err == nil {
		return
	}
	// Fallback: reply via multicast UDP with announce=false.
	if !svc.canAnnounce() {
		return
	}
	payload, err := encodeAnnouncement(self, port, false)
	if err != nil {
		return
	}
	_ = sendMulticastOnNet(netw, svc.multicastAddr, svc.multicastPort, payload)
}
