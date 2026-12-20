package discovery

import (
	"net/netip"
	"testing"
)

func TestCandidatesRejectUnsafeAndKeepIPv6(t *testing.T) {
	for _, row := range []struct {
		label, ip string
		port      int
	}{
		{"Line\nBreak", "192.168.1.2", 1000}, {"Room 1", "8.8.8.8", 1000}, {"Room 1", "127.0.0.1", 1000}, {"Room 1", "192.168.1.2", 0},
	} {
		if _, ok := candidate(row.label, netip.MustParseAddr(row.ip), row.port); ok {
			t.Fatalf("accepted %#v", row)
		}
	}
	c, ok := candidate("Office 1", netip.MustParseAddr("fd00::2"), 7890)
	if !ok || c.Address != "[fd00::2]:7890" {
		t.Fatalf("candidate=%+v ok=%v", c, ok)
	}
}

func TestLinkLocalIPv6RequiresExplicitScope(t *testing.T) {
	a := netip.MustParseAddr("fe80::1234")
	if _, ok := candidate("Office", scopedAddress(a, ""), 7890); ok {
		t.Fatal("accepted link-local candidate without local scope")
	}
	c, ok := candidate("Office", scopedAddress(a, "eth0"), 7890)
	if !ok || c.Address != "[fe80::1234%eth0]:7890" {
		t.Fatalf("candidate=%+v ok=%v", c, ok)
	}
	for _, addr := range []string{"[fe80::1234]:7890", "[fe80::1234%other]:7890", "[fd00::1%eth0]:7890", "[2001:db8::1]:7890"} {
		if stop, err := Announce("Office", addr, "eth0"); err == nil {
			stop()
			t.Errorf("accepted %s", addr)
		}
	}
}
