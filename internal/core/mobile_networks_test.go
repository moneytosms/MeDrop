package core

import (
	"testing"
)

func TestMobileNetworksPrefixAndScanHosts(t *testing.T) {
	t.Cleanup(func() { SetMobileNetworks(nil) })

	SetMobileNetworks([]MobileNetwork{
		{Kind: "lan", Interface: "wlan0", Address: "192.168.43.1", Prefix: 24},
		{Kind: "mesh", Interface: "tun0", Address: "100.101.2.3", Prefix: 32},
		{Kind: "lan", Interface: "wlan1", Address: "192.168.50.1", Prefix: 7},  // rejected: < 8
		{Kind: "lan", Interface: "wlan2", Address: "192.168.60.1", Prefix: 33}, // rejected: > 32
		{Kind: "lan", Interface: "wlan3", Address: "192.168.70.1", Prefix: 0},  // rejected: missing
	})

	nets, err := localNetworks()
	if err != nil {
		t.Fatalf("localNetworks: %v", err)
	}
	if len(nets) != 2 {
		t.Fatalf("got %d networks, want 2: %+v", len(nets), nets)
	}

	hosts, _ := scanHosts(nets)
	if len(hosts) != 253 {
		t.Fatalf("scanHosts for 192.168.43.1/24 + mesh returned %d hosts, want 253", len(hosts))
	}

	meshOnly, _ := scanHosts([]localNetwork{nets[1]})
	if len(meshOnly) != 0 {
		t.Fatalf("scanHosts for mesh returned %d hosts, want 0", len(meshOnly))
	}
}
