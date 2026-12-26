package core

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/netip"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

func TestReceivingIsOneSwitch(t *testing.T) {
	old := localNetworks
	localNetworks = func() ([]localNetwork, error) {
		return []localNetwork{{Kind: "mesh", Interface: "test0", Address: "127.0.0.1"}}, nil
	}
	t.Cleanup(func() { localNetworks = old }) // runs after the daemon has stopped
	a := startAlone(t, "A", ListenAuto)
	if v := controlJSON[listeningView](t, a, "/v1/listening"); v.Asked || v.On || v.Reachable {
		t.Fatalf("listening before anyone turned it on: %+v", v)
	}
	if controlJSON[homeView](t, a, "/v1/home").Self.Address != "127.0.0.1:0" {
		t.Fatal("an address was offered while receiving is off")
	}
	post(t, a, "/v1/listening", map[string]bool{"on": true}, 200)
	if v := controlJSON[listeningView](t, a, "/v1/listening"); !v.Asked || !v.On || !v.Reachable {
		t.Fatalf("not listening after it was turned on: %+v", v)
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
		t.Fatal("the offered address is closed")
	}
	active, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	post(t, a, "/v1/listening", map[string]bool{"on": false}, 200)
	if v := controlJSON[listeningView](t, a, "/v1/listening"); v.On || !v.Asked || v.Reachable {
		t.Fatalf("still listening after it was turned off: %+v", v)
	}
	// macOS can answer for a moment after the socket is closed.
	waitFor(t, "the port to close", func() bool { return !reachable() })
	_ = active.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := active.Read(make([]byte, 1)); err == nil {
		t.Fatal("receiving off left an established peer connection open")
	}
}

func TestOnlyPrivateNetworksAreUsed(t *testing.T) {
	for _, c := range []struct {
		name, prefix, kind string
		tunnel             bool
	}{
		{"en0", "192.168.1.7/24", "lan", false},
		{"utun4", "100.101.2.3/32", "mesh", true},
		{"tailscale0", "100.101.2.3/32", "mesh", false},
		{"wg0", "10.8.0.2/24", "", true}, // a work VPN is not a room of friends
		{"en0", "100.101.2.3/24", "", false},
		{"en0", "203.0.113.4/24", "", false},
		{"rmnet_data0", "10.1.2.3/30", "", false},
		{"docker0", "172.17.0.1/16", "", false},
		{"br-abc123", "172.18.0.1/16", "", false},
		{"virbr0", "192.168.122.1/24", "", false},
		{"vmnet1", "192.168.50.1/24", "", false},
		{"vboxnet0", "192.168.56.1/24", "", false},
		{"bridge0", "192.168.3.1/24", "", false},
		{"bridge1", "192.168.4.1/24", "", false},
		{"bridge101", "192.168.64.1/24", "", false},
		{"tap0", "192.168.1.8/24", "", false},
		{"en0", "fe80::1/64", "", false},
		// Hotspots across OSes.
		{"wlan0", "10.42.0.1/24", "lan", false},
		{"ap0", "10.42.0.1/24", "lan", false},
		{"bridge100", "192.168.2.1/24", "lan", false},
		{"bridge100", "192.168.64.1/24", "lan", false},
		{"Local Area Connection* 10", "192.168.137.1/24", "lan", false},
		{"swlan0", "192.168.43.1/24", "lan", false},
		{"rndis0", "192.168.42.129/24", "lan", false},
	} {
		n, ok := describeNetwork(c.name, c.tunnel, netip.MustParsePrefix(c.prefix))
		if ok != (c.kind != "") || ok && n.Kind != c.kind {
			t.Errorf("%s %s: %+v %v", c.name, c.prefix, n, ok)
		}
	}
}

func TestAutoListenerClosesActiveConnectionWhenNetworkChanges(t *testing.T) {
	der, key, err := newCertificate()
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	a := &autoListener{open: map[string]*openListener{}, serve: func() *http.Server {
		return &http.Server{TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}}}
	}}
	network := localNetwork{Kind: "lan", Interface: "test0", Address: "127.0.0.1"}
	a.reconcile(context.Background(), []localNetwork{network}, false)
	address := a.open[network.Address].address
	active, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	a.reconcile(context.Background(), nil, false)
	if len(a.open) != 0 {
		t.Fatal("old listener remained after its network disappeared")
	}
	_ = active.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := active.Read(make([]byte, 1)); err == nil {
		t.Fatal("network removal left an active connection open")
	}
}

func TestReceivingOffWinsAgainstAnOlderNetworkRefresh(t *testing.T) {
	old := localNetworks
	started, release := make(chan struct{}), make(chan struct{})
	var calls syncatomic.Int32
	localNetworks = func() ([]localNetwork, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return []localNetwork{{Kind: "lan", Interface: "test0", Address: "127.0.0.1"}}, nil
	}
	t.Cleanup(func() { localNetworks = old })
	a := &autoListener{open: map[string]*openListener{}, serve: func() *http.Server { return &http.Server{} }}
	d := &daemon{data: db{Config: DaemonConfig{Listening: ListeningSettings{On: true}}}}
	older := make(chan struct{})
	go func() { a.follow(context.Background(), d); close(older) }()
	<-started
	d.mu.Lock()
	d.data.Config.Listening.On = false
	d.mu.Unlock()
	timer := time.AfterFunc(20*time.Millisecond, func() { close(release) })
	a.follow(context.Background(), d)
	timer.Stop()
	<-older
	if len(a.open) != 0 {
		t.Fatalf("stale refresh reopened listener after Receiving off: %d (calls %d)", len(a.open), calls.Load())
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

func TestHomeInTheBackgroundAsksNobody(t *testing.T) {
	a, _ := startDaemonPair(t)
	v := controlJSON[homeView](t, a, "/v1/home?background=1")
	time.Sleep(time.Second)
	if v = controlJSON[homeView](t, a, "/v1/home?background=1"); v.People[0].Presence != "unknown" {
		t.Fatalf("looked for devices while nobody was watching: %+v", v.People)
	}
}
