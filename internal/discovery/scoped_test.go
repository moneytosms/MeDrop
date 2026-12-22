package discovery

import (
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
)

func TestScopedPacketRejectsWrongInterfaceRouteAndTTL(t *testing.T) {
	scope := scopedInterface{name: "fixture", index: 7, addr: netip.MustParseAddr("192.168.4.2"), prefix: netip.MustParsePrefix("192.168.4.0/24")}
	cm := ipv4.ControlMessage{IfIndex: 7, TTL: 255, Dst: net.IP(scopedGroup.AsSlice())}
	src := &net.UDPAddr{IP: net.ParseIP("192.168.4.3"), Port: 45678}
	if !scope.acceptPacket(&cm, src, scopedGroup) {
		t.Fatal("valid scoped packet refused")
	}
	for _, bad := range []ipv4.ControlMessage{
		{IfIndex: 8, TTL: 255, Dst: cm.Dst}, {IfIndex: 7, TTL: 254, Dst: cm.Dst}, {IfIndex: 7, TTL: 255, Dst: net.ParseIP("192.168.4.2")},
	} {
		if scope.acceptPacket(&bad, src, scopedGroup) {
			t.Fatal("wrong packet metadata accepted")
		}
	}
	for _, ip := range []string{"192.168.5.3", "8.8.8.8", "127.0.0.1", "192.168.4.255", "192.168.4.0", "192.168.4.2", "224.0.0.251"} {
		if scope.acceptPacket(&cm, &net.UDPAddr{IP: net.ParseIP(ip), Port: 45678}, scopedGroup) {
			t.Fatalf("unexpected source %s accepted", ip)
		}
	}
	if scope.acceptPacket(nil, src, scopedGroup) {
		t.Fatal("missing interface metadata accepted")
	}
}

func TestScopedDNSOnlyOneServiceAndPinnedSourceAddress(t *testing.T) {
	zone, err := scopedZone("Example Device", "192.168.4.3:47101")
	if err != nil {
		t.Fatal(err)
	}
	q := new(dns.Msg)
	q.SetQuestion(scopedService, dns.TypePTR)
	q.RecursionDesired = false
	q.Question[0].Qclass |= 0x8000
	raw, _ := q.Pack()
	reply := scopedResponse(raw, zone, 45678)
	if len(reply) == 0 || len(reply) > scopedPacketLimit {
		t.Fatal("bounded DNS response unavailable")
	}
	src := netip.MustParseAddr("192.168.4.3")
	c, ok := parseScopedResponse(reply, q.Id, src)
	if !ok || c.Name != "Example Device" || c.Address != "192.168.4.3:47101" {
		t.Fatalf("invalid candidate %v", c)
	}
	if _, ok = parseScopedResponse(reply, q.Id+1, src); ok {
		t.Fatal("wrong query id accepted")
	}
	if _, ok = parseScopedResponse(reply, q.Id, netip.MustParseAddr("192.168.4.8")); ok {
		t.Fatal("spoofed other endpoint accepted")
	}
	var msg dns.Msg
	if err = msg.Unpack(reply); err != nil {
		t.Fatal(err)
	}
	for _, r := range msg.Answer {
		if r.Header().Ttl > 30 {
			t.Fatal("unbounded advertised TTL")
		}
	}
	// A duplicate or conflicting matching A record is not a candidate.
	for _, r := range msg.Answer {
		if rr, ok := r.(*dns.A); ok {
			msg.Answer = append(msg.Answer, dns.Copy(rr))
			break
		}
	}
	ambiguous, _ := msg.Pack()
	if _, ok = parseScopedResponse(ambiguous, q.Id, src); ok {
		t.Fatal("ambiguous address accepted")
	}
	q.Question[0].Name = "example.com."
	raw, _ = q.Pack()
	if scopedResponse(raw, zone, 45678) != nil {
		t.Fatal("answered unrelated DNS question")
	}
	q.Question[0].Name = scopedService
	q.Question[0].Qclass = dns.ClassINET
	raw, _ = q.Pack()
	if scopedResponse(raw, zone, 5353) != nil {
		t.Fatal("multicast-only response accepted")
	}
	if scopedResponse([]byte(strings.Repeat("x", scopedPacketLimit+1)), zone, 45678) != nil {
		t.Fatal("oversized query accepted")
	}
}

func TestScopedInterfaceRefusesPublicWildcardLoopback(t *testing.T) {
	for _, endpoint := range []string{"0.0.0.0:47101", "127.0.0.1:47101", "8.8.8.8:47101", "[fd00::1]:47101", "hostname:47101", "192.168.1.5:0", "192.168.1.5:47101"} {
		if _, err := selectScopedInterface(endpoint, ""); err == nil {
			t.Fatalf("unsafe or absent interface accepted: %s", endpoint)
		}
		if _, err := selectScopedInterface(endpoint, "nonexistent-fixture-nic"); err == nil {
			t.Fatal("missing interface accepted")
		}
	}
}

func TestScopedStatusExpiresAndDoesNotAliasCache(t *testing.T) {
	if s := (*ScopedDiscovery)(nil).Status(); s.Enabled || len(s.Candidates) != 0 {
		t.Fatal("default enabled")
	}
	now := time.Now()
	s := &ScopedDiscovery{status: ScopedStatus{Enabled: true, Advertising: true, LastScan: &now, Candidates: []Candidate{{Name: "fixture", Address: "192.168.4.3:47101"}}}}
	first := s.Status()
	first.Candidates[0].Name = "changed"
	*first.LastScan = time.Now().Add(-time.Hour)
	if s.Status().Candidates[0].Name != "fixture" {
		t.Fatal("caller mutated cache")
	}
	old := time.Now().Add(-time.Minute)
	s.status.LastScan = &old
	if len(s.Status().Candidates) != 0 {
		t.Fatal("expired cache displayed")
	}
	s.status.LastScan = &now
	s.status.Advertising = false
	if len(s.Status().Candidates) != 0 {
		t.Fatal("disabled scope cache displayed")
	}
}
