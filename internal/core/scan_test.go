package core

import (
	"context"
	"net"
	"net/netip"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

func TestScanSubnetUsesInjectedDialerAndExcludesOwnAddress(t *testing.T) {
	var calls syncatomic.Int32
	got := scanSubnet(context.Background(), []localNetwork{{Kind: "lan", Address: "192.168.9.1", Prefix: netip.MustParsePrefix("192.168.9.0/28")}},
		func(ctx context.Context, network, address string, timeout time.Duration) (net.Conn, error) {
			calls.Add(1)
			client, server := net.Pipe()
			go server.Close()
			return client, nil
		})
	if len(got) != 13 || calls.Load() != 13 {
		t.Fatalf("got %d open targets after %d dials, want 13", len(got), calls.Load())
	}
}

func TestFallbackScanGatingAndNetworkRateLimit(t *testing.T) {
	if fallbackScanNeeded(true, false) || fallbackScanNeeded(false, true) || !fallbackScanNeeded(false, false) {
		t.Fatal("fallback scan gating is incorrect")
	}
	networks := []localNetwork{
		{Kind: "mesh", Interface: "tailscale0", Prefix: netip.MustParsePrefix("100.64.0.0/24")},
		{Kind: "lan", Interface: "wifi0", Prefix: netip.MustParsePrefix("192.168.1.0/24")},
		{Kind: "lan", Interface: "eth0", Prefix: netip.MustParsePrefix("10.0.0.0/24")},
		{Kind: "lan", Interface: "wifi1", Prefix: netip.MustParsePrefix("172.16.0.0/24")},
		{Kind: "lan", Interface: "eth1", Prefix: netip.MustParsePrefix("192.168.2.0/24")},
	}
	now := time.Now()
	last := map[string]time.Time{scanNetworkKey(networks[1]): now.Add(-30 * time.Second)}
	got := scanNetworksDue(networks, last, now)
	if len(got) != 3 || got[0].Interface != "eth0" || got[1].Interface != "wifi1" || got[2].Interface != "eth1" {
		t.Fatalf("unexpected due networks: %+v", got)
	}
	for _, n := range got {
		last[scanNetworkKey(n)] = now
	}
	if again := scanNetworksDue(networks, last, now.Add(20*time.Second)); len(again) != 0 {
		t.Fatalf("rate limited networks scanned again: %+v", again)
	}
}

func TestScanSubnetSkipsKnownAddressBeforeDial(t *testing.T) {
	dials := 0
	got := scanSubnetKnown(context.Background(), []localNetwork{{Kind: "lan", Address: "192.168.9.1", Prefix: netip.MustParsePrefix("192.168.9.0/30")}},
		map[string]bool{"192.168.9.2:49821": true}, func(context.Context, string, string, time.Duration) (net.Conn, error) {
			dials++
			return nil, nil
		})
	if len(got) != 0 || dials != 0 {
		t.Fatalf("known host was probed: candidates=%v dials=%d", got, dials)
	}
}
