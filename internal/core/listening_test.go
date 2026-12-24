package core

import (
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestAutoListensOnlyOnApprovedNetworks(t *testing.T) {
	here := []localNetwork{{Kind: "lan", Interface: "test0", Network: "192.168.77.0/24", Address: "127.0.0.1"}}
	old := localNetworks
	localNetworks = func() ([]localNetwork, error) { return append([]localNetwork(nil), here...), nil }
	a := startAlone(t, "A", ListenAuto)
	t.Cleanup(func() { localNetworks = old }) // the daemon stops first
	v := controlJSON[listeningView](t, a, "/v1/listening")
	if !v.Auto || v.Asked || v.On || len(v.Networks) != 1 || v.Networks[0].Allowed {
		t.Fatalf("listening before anyone agreed: %+v", v)
	}
	if controlJSON[homeView](t, a, "/v1/home").Self.Address != "127.0.0.1:0" {
		t.Fatal("an address was offered while receiving is off")
	}
	for _, bad := range []string{"0.0.0.0/0", "8.8.8.0/24", "192.168.77.3/24", "100.64.0.0/16", "nope"} {
		post(t, a, "/v1/listening", map[string]any{"networks": []string{bad}}, 400)
	}
	post(t, a, "/v1/listening", map[string]any{"networks": []string{"192.168.77.0/24"}}, 200)
	v = controlJSON[listeningView](t, a, "/v1/listening")
	if !v.Asked || !v.On || !v.Networks[0].Allowed {
		t.Fatalf("not listening after approval: %+v", v)
	}
	address := controlJSON[homeView](t, a, "/v1/home").Self.Address
	reachable := func() bool {
		c, err := net.DialTimeout("tcp", address, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	if !reachable() {
		t.Fatal("approved address is closed")
	}
	post(t, a, "/v1/listening", map[string]any{"networks": []string{}}, 200)
	if v = controlJSON[listeningView](t, a, "/v1/listening"); v.On || !v.Asked || reachable() {
		t.Fatal("still listening after it was turned off")
	}
}

func TestOnlyPrivateNetworksAreOffered(t *testing.T) {
	for _, c := range []struct {
		name, prefix, kind, network string
		tunnel                      bool
	}{
		{"en0", "192.168.1.7/24", "lan", "192.168.1.0/24", false},
		{"utun4", "100.101.2.3/32", "tailscale", meshNetworkName, true},
		{"tailscale0", "100.101.2.3/32", "tailscale", meshNetworkName, false},
		{"wg0", "10.8.0.2/24", "vpn", "10.8.0.0/24", true},
		{"en0", "100.101.2.3/24", "", "", false}, // carrier network, not Tailscale
		{"en0", "203.0.113.4/24", "", "", false},
		{"rmnet_data0", "10.1.2.3/30", "", "", false},
		{"docker0", "172.17.0.1/16", "", "", false},
		{"en0", "fe80::1/64", "", "", false},
	} {
		n, ok := describeNetwork(c.name, c.tunnel, netip.MustParsePrefix(c.prefix))
		if ok != (c.kind != "") || n.Kind != c.kind && ok || n.Network != c.network {
			t.Errorf("%s %s: %+v %v", c.name, c.prefix, n, ok)
		}
	}
}

func TestHomeWaitsForAChange(t *testing.T) {
	a, _ := startDaemonPair(t)
	v := controlJSON[homeView](t, a, "/v1/home")
	waitFor(t, "presence to settle", func() bool {
		v = controlJSON[homeView](t, a, "/v1/home")
		return v.People[0].Presence == "ready"
	})
	// Follow the first look around until it is quiet.
	answered := make(chan homeView, 1)
	for quiet := false; !quiet; {
		go func() { answered <- controlJSON[homeView](t, a, "/v1/home?since="+v.Revision) }()
		select {
		case next := <-answered:
			if next.Revision == v.Revision {
				t.Fatal("answered early without a change")
			}
			v = next
		case <-time.After(3 * homeTick):
			quiet = true
		}
	}
	post(t, a, "/v1/send", map[string]any{"peer": "B", "kind": "text", "text": "hi"}, 202)
	select {
	case next := <-answered:
		if len(next.Sending) != 1 || next.Revision == v.Revision {
			t.Fatalf("change not described: %+v", next)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a new transfer did not wake the client")
	}
}
