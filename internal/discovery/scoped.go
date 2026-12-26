package discovery

// The optional daemon adapter is intentionally narrower than the standalone
// helper: interface-scoped IPv4 DNS-SD query/response, no IPv6 or fallback.

import (
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"
	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
)

const scopedService = Service + ".local."
const scopedPacketLimit = 1232
const scopedCandidateLimit = 64
const scopedCacheTTL = 45 * time.Second

var scopedGroup = netip.MustParseAddr("224.0.0.251")

type scopedInterface struct {
	name   string
	index  int
	addr   netip.Addr
	prefix netip.Prefix
}

func selectScopedInterface(endpoint, iface string) (scopedInterface, error) {
	var bad scopedInterface
	ep, err := netip.ParseAddrPort(endpoint)
	if err != nil || !ep.Addr().Is4() || !ep.Addr().IsPrivate() || ep.Port() == 0 || iface == "" || len(iface) > 128 {
		return bad, errors.New("managed discovery requires an explicit private IPv4 listener and interface")
	}
	nic, err := net.InterfaceByName(iface)
	if err != nil || nic.Flags&(net.FlagUp|net.FlagMulticast) != net.FlagUp|net.FlagMulticast || nic.Flags&net.FlagLoopback != 0 {
		return bad, errors.New("managed discovery interface is unavailable or not multicast-capable")
	}
	addrs, err := nic.Addrs()
	if err != nil {
		return bad, errors.New("cannot inspect selected interface")
	}
	for _, candidate := range addrs {
		p, e := netip.ParsePrefix(candidate.String())
		if e == nil && p.Addr() == ep.Addr() && p.Bits() >= 1 {
			return scopedInterface{name: iface, index: nic.Index, addr: ep.Addr(), prefix: p.Masked()}, nil
		}
	}
	return bad, errors.New("listener address is not assigned to the selected interface")
}

func (s scopedInterface) acceptPacket(cm *ipv4.ControlMessage, from *net.UDPAddr, dst netip.Addr) bool {
	if cm == nil || from == nil || cm.IfIndex != s.index || cm.TTL != 255 || from.Port < 1 || from.Port > 65535 {
		return false
	}
	source, ok := netip.AddrFromSlice(from.IP)
	dest, dok := netip.AddrFromSlice(cm.Dst)
	if !ok || !dok {
		return false
	}
	source = source.Unmap()
	// Only private unicast senders on the selected assigned subnet; no
	// broadcasts, routed queries or misleading advertisement from another NIC.
	if !source.Is4() || !source.IsPrivate() || source == s.addr || !s.prefix.Contains(source) {
		return false
	}
	// Do not answer subnet network or broadcast addresses when the prefix
	// has reserved endpoints. /31 and /32 have no broadcast in this sense.
	if s.prefix.Bits() < 31 {
		network := s.prefix.Addr().As4()
		x := source.As4()
		broadcast := network
		for bit := s.prefix.Bits(); bit < 32; bit++ {
			broadcast[bit/8] |= byte(1 << (7 - bit%8))
		}
		if x == broadcast || x == network {
			return false
		}
	}
	return dest.Unmap() == dst
}

func scopedZone(label, endpoint string) (*mdns.MDNSService, error) {
	ep, err := netip.ParseAddrPort(endpoint)
	if err != nil || !ep.Addr().Is4() || !ep.Addr().IsPrivate() || !cleanLabel(label) || ep.Port() == 0 {
		return nil, errors.New("invalid scoped discovery label or endpoint")
	}
	instance := "DeviceShare-" + strconv.Itoa(int(ep.Port())) + "-" + strings.ReplaceAll(ep.Addr().String(), ".", "-")
	return mdns.NewMDNSService(instance, Service, "local.", strings.ToLower(instance)+".local.", int(ep.Port()), []net.IP{net.IP(ep.Addr().AsSlice())}, []string{"label=" + label})
}

// Respond only to our PTR query and only via unicast. The caller has already
// verified the ingress interface, source subnet and TTL; never answer arbitrary
// DNS questions or send records for anything except this listener.
func scopedResponse(packet []byte, zone *mdns.MDNSService, sourcePort int) []byte {
	if len(packet) == 0 || len(packet) > scopedPacketLimit {
		return nil
	}
	var q dns.Msg
	if q.Unpack(packet) != nil || q.Response || q.Opcode != dns.OpcodeQuery || q.Rcode != dns.RcodeSuccess || q.Truncated || len(q.Question) != 1 {
		return nil
	}
	question := q.Question[0]
	if !strings.EqualFold(question.Name, scopedService) || question.Qtype != dns.TypePTR || question.Qclass&0x7fff != dns.ClassINET || sourcePort == 5353 && question.Qclass&0x8000 == 0 {
		return nil
	}
	question.Name = scopedService
	records := zone.Records(question)
	if len(records) == 0 || len(records) > 8 {
		return nil
	}
	for _, r := range records {
		r.Header().Ttl = min(r.Header().Ttl, 30)
	}
	answer := dns.Msg{MsgHdr: dns.MsgHdr{Id: q.Id, Response: true, Authoritative: true}, Answer: records, Compress: true}
	// A query from an ephemeral port is a legacy unicast query; echo the
	// question and keep the TTL bounded. No recursion or internet resolver.
	if sourcePort != 5353 {
		answer.Question = q.Question
	}
	raw, err := answer.Pack()
	if err != nil || len(raw) > scopedPacketLimit {
		return nil
	}
	return raw
}

func parseScopedResponse(packet []byte, id uint16, source netip.Addr) (Candidate, bool) {
	if len(packet) == 0 || len(packet) > scopedPacketLimit {
		return Candidate{}, false
	}
	var msg dns.Msg
	if msg.Unpack(packet) != nil || !msg.Response || msg.Id != id || !msg.Authoritative || msg.Truncated || msg.Rcode != dns.RcodeSuccess || msg.Opcode != dns.OpcodeQuery {
		return Candidate{}, false
	}
	rows := append(msg.Answer, msg.Extra...)
	if len(rows) == 0 || len(rows) > 12 {
		return Candidate{}, false
	}
	instance := ""
	for _, row := range rows {
		if rr, ok := row.(*dns.PTR); ok && strings.EqualFold(rr.Hdr.Name, scopedService) {
			if instance != "" || rr.Hdr.Ttl == 0 || rr.Hdr.Class&0x7fff != dns.ClassINET || !strings.HasSuffix(strings.ToLower(rr.Ptr), "."+scopedService) {
				return Candidate{}, false
			}
			instance = strings.ToLower(rr.Ptr)
		}
	}
	if instance == "" {
		return Candidate{}, false
	}
	target, label := "", ""
	port := 0
	txtSeen := false
	for _, row := range rows {
		if !strings.EqualFold(row.Header().Name, instance) {
			continue
		}
		if row.Header().Ttl == 0 || row.Header().Class&0x7fff != dns.ClassINET {
			return Candidate{}, false
		}
		switch rr := row.(type) {
		case *dns.SRV:
			if target != "" || rr.Port == 0 || !strings.HasSuffix(strings.ToLower(rr.Target), ".local.") {
				return Candidate{}, false
			}
			target, port = strings.ToLower(rr.Target), int(rr.Port)
		case *dns.TXT:
			if txtSeen || len(rr.Txt) != 1 || !strings.HasPrefix(rr.Txt[0], "label=") {
				return Candidate{}, false
			}
			txtSeen = true
			label = unescapeTXT(strings.TrimPrefix(rr.Txt[0], "label="))
		}
	}
	if target == "" || !cleanLabel(label) {
		return Candidate{}, false
	}
	found := false
	for _, row := range rows {
		rr, ok := row.(*dns.A)
		if !ok || !strings.EqualFold(rr.Hdr.Name, target) {
			continue
		}
		addr, valid := netip.AddrFromSlice(rr.A)
		if found || !valid || addr.Unmap() != source || rr.Hdr.Ttl == 0 || rr.Hdr.Class&0x7fff != dns.ClassINET {
			return Candidate{}, false
		}
		found = true
	}
	if !found {
		return Candidate{}, false
	}
	return candidate(label, source, port)
}

type ScopedStatus struct {
	Enabled     bool        `json:"enabled"`
	Interface   string      `json:"interface,omitempty"`
	Advertising bool        `json:"advertising"`
	LastScan    *time.Time  `json:"last_scan,omitempty"`
	Candidates  []Candidate `json:"candidates"`
}

type ScopedDiscovery struct {
	mu     sync.Mutex
	status ScopedStatus
	stop   func()
}

func (s *ScopedDiscovery) Status() ScopedStatus {
	if s == nil {
		return ScopedStatus{Candidates: []Candidate{}}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.status
	if v.LastScan != nil {
		scan := *v.LastScan
		v.LastScan = &scan
	}
	v.Candidates = []Candidate{}
	if v.LastScan != nil && v.Advertising && time.Since(*v.LastScan) <= scopedCacheTTL {
		v.Candidates = append(v.Candidates, s.status.Candidates...)
	}
	return v
}

func (s *ScopedDiscovery) Stop() {
	if s != nil && s.stop != nil {
		s.stop()
	}
}
