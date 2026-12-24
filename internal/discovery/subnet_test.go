package discovery

import (
	"net/netip"
	"testing"
)

func TestIPv4ScanHostsBoundsPrivatePrefixes(t *testing.T) {
	cases := []struct {
		prefix string
		own    string
		want   int
	}{
		{"192.168.4.0/16", "192.168.4.8", 253},
		{"192.168.4.0/24", "192.168.4.8", 253},
		{"192.168.4.16/28", "192.168.4.19", 13},
	}
	for _, tc := range cases {
		got := IPv4ScanHosts(netip.MustParsePrefix(tc.prefix), netip.MustParseAddr(tc.own))
		if len(got) != tc.want {
			t.Errorf("%s: got %d hosts, want %d", tc.prefix, len(got), tc.want)
		}
		for _, ip := range got {
			if ip.String() == tc.own || !ip.IsPrivate() {
				t.Errorf("included own or non-private address %s", ip)
			}
		}
	}
}

func TestIPv4ScanHostsRejectsNonPrivateAndIPv6(t *testing.T) {
	for _, tc := range []struct{ prefix, own string }{{"8.8.8.0/24", "8.8.8.3"}, {"fd00::/64", "fd00::1"}, {"0.0.0.0/0", "8.8.8.8"}} {
		if got := IPv4ScanHosts(netip.MustParsePrefix(tc.prefix), netip.MustParseAddr(tc.own)); len(got) != 0 {
			t.Errorf("%s yielded %d hosts", tc.prefix, len(got))
		}
	}
}
