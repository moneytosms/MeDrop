package core

import (
	"context"
	"crypto/tls"
	"deviceshare/internal/discovery"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestScanAsksOnlyTheLocalNetworks(t *testing.T) {
	lan := func(name, address, prefix string) localNetwork {
		return localNetwork{Kind: "lan", Interface: name, Address: address, Prefix: netip.MustParsePrefix(prefix)}
	}
	hosts, key := scanHosts([]localNetwork{
		{Kind: "mesh", Interface: "tailscale0", Address: "100.64.0.1", Prefix: netip.MustParsePrefix("100.64.0.0/24")},
		lan("a", "192.168.9.1", "192.168.9.0/29"),
		lan("b", "10.0.0.2", "10.0.0.0/30"),
		lan("c", "172.16.0.1", "172.16.0.0/30"),
		lan("d", "192.168.7.1", "192.168.7.0/30"),
	})
	if got := strings.Join(hosts, " "); got != "192.168.9.2:49821 192.168.9.3:49821 192.168.9.4:49821 192.168.9.5:49821 192.168.9.6:49821 10.0.0.1:49821 172.16.0.2:49821" {
		t.Fatalf("asked %s", got)
	}
	if _, other := scanHosts([]localNetwork{lan("a", "192.168.8.1", "192.168.8.0/24")}); other == key || other == "" {
		t.Fatal("moving to another network would not scan again")
	}
}

func scannedNames(d *daemon) string {
	return scannedNamesFromView(d.homeView("Me"))
}

func scannedNamesFromView(view homeView) string {
	var names []string
	for _, n := range view.Nearby {
		names = append(names, n.Name+"/"+n.Device)
	}
	return strings.Join(names, " ")
}

func TestScanFindsARealDevice(t *testing.T) {
	old := localNetworks
	localNetworks = func() ([]localNetwork, error) {
		return []localNetwork{{Kind: "mesh", Interface: "test0", Address: "127.0.0.1"}}, nil
	}
	t.Cleanup(func() { localNetworks = old })
	b := startAlone(t, "Desk", ListenAuto)
	post(t, b, "/v1/listening", map[string]bool{"on": true}, 200)
	at := controlJSON[homeView](t, b, "/v1/home").Self.Address

	closed := httptest.NewServer(nil)
	plain := httptest.NewServer(http.NotFoundHandler()) // answers, but is not MeDrop
	defer plain.Close()
	gone := closed.Listener.Addr().String()
	closed.Close()

	d := &daemon{fixedAddress: "127.0.0.1:0", cert: tls.Certificate{Certificate: [][]byte{[]byte("me")}}}
	d.findAt(context.Background(), []string{gone, plain.Listener.Addr().String(), at})
	if got := scannedNames(d); got != "Desk/"+ownDevice() {
		t.Fatalf("found %q", got)
	}
	// It stays while it answers, and goes when it does not.
	d.findAt(context.Background(), []string{at})
	if got := scannedNames(d); got != "Desk/"+ownDevice() {
		t.Fatalf("second scan found %q", got)
	}
	post(t, b, "/v1/listening", map[string]bool{"on": false}, 200)
	d.findAt(context.Background(), []string{at})
	if got := scannedNames(d); got != "" {
		t.Fatalf("still showing %q", got)
	}
}

func TestScanKeepsSilentDeviceWhenAnotherDeviceAnnounces(t *testing.T) {
	old := localNetworks
	localNetworks = func() ([]localNetwork, error) {
		return []localNetwork{{Kind: "mesh", Interface: "test0", Address: "127.0.0.1"}}, nil
	}
	t.Cleanup(func() { localNetworks = old })
	cert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{
		fixedAddress: "127.0.0.1:0",
		auto:         &autoListener{},
		data:         db{Config: DaemonConfig{Listening: ListeningSettings{On: true}}},
		cert:         cert,
	}
	d.live.scanned = []discovery.Candidate{{Address: "192.168.1.3:49821"}}
	d.live.peeked = map[string]peekedPin{
		"192.168.1.2:49821": {pin: "announced", about: nearbyAbout{name: "Announced"}, at: time.Now()},
		"192.168.1.3:49821": {pin: "silent", about: nearbyAbout{name: "Silent"}, at: time.Now()},
	}
	d.live.scanAt = time.Now()

	announced := []discovery.Candidate{{Name: "Announced", Address: "192.168.1.2:49821"}}
	d.scanNearbyNow(context.Background(), true)
	if got := scannedNamesFromView(d.homeViewWithAnnounced("Me", announced)); got != "Announced/ Silent/" {
		t.Fatalf("nearby after refresh = %q", got)
	}
	d.live.scanAt = time.Now()
	d.scanNearbyNow(context.Background(), true)
	if got := scannedNamesFromView(d.homeViewWithAnnounced("Me", announced)); got != "Announced/ Silent/" {
		t.Fatalf("nearby after next refresh = %q", got)
	}
}

func TestScanIntervalsDependOnLastScan(t *testing.T) {
	if got := nearbyScanInterval(false); got != 10*time.Second {
		t.Fatalf("nothing found in last scan: interval %s, want 10s", got)
	}
	if got := nearbyScanInterval(true); got != time.Minute {
		t.Fatalf("device found in last scan: interval %s, want 60s", got)
	}
}

func TestOrderScanHostsChecksKnownFirst(t *testing.T) {
	hosts := []string{"192.168.1.2:49821", "192.168.1.3:49821", "192.168.1.4:49821", "192.168.1.5:49821"}
	known := []string{"192.168.1.99:49821", "192.168.1.4:49821", "192.168.1.4:49821", "192.168.1.3:49821"}
	got := orderScanHosts(hosts, known)
	want := "192.168.1.4:49821 192.168.1.3:49821 192.168.1.2:49821 192.168.1.5:49821"
	if strings.Join(got, " ") != want {
		t.Fatalf("ordered hosts = %s, want %s", strings.Join(got, " "), want)
	}
}

func TestScanRunsWhileReceivingIsOff(t *testing.T) {
	old := localNetworks
	localNetworks = func() ([]localNetwork, error) {
		return []localNetwork{{Kind: "lan", Interface: "test0", Address: "127.0.0.1", Prefix: netip.MustParsePrefix("127.0.0.0/30")}}, nil
	}
	t.Cleanup(func() { localNetworks = old })
	cert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{
		fixedAddress: "127.0.0.1:0",
		auto:         &autoListener{},
		data:         db{Config: DaemonConfig{Visibility: visibilityOff, Listening: ListeningSettings{Asked: true, On: false}}},
		cert:         cert,
	}
	d.scanNearby(context.Background())
	d.live.mu.Lock()
	scannedAt := d.live.scanAt
	d.live.mu.Unlock()
	if scannedAt.IsZero() {
		t.Fatal("scanNearby did not run while visibility is off")
	}
}

func TestAskingAStrangerRevealsNothingAndBelievesLittle(t *testing.T) {
	cert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	own, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	seen := map[string]bool{}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen[fingerprint(r.TLS.PeerCertificates[0].Raw)] = true
		io.WriteString(w, `{"name":"Evil\u202e\u0007 box","device":"<b>","fingerprint":"`+strings.Repeat("a", 64)+`"}`)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAnyClientCert}
	server.StartTLS()
	defer server.Close()
	d := &daemon{cert: own}
	address, pin := server.Listener.Addr().String(), fingerprint(cert.Certificate[0])
	for range 2 {
		if got := d.aboutPeer(context.Background(), address, pin); got.device != "" || strings.ContainsAny(got.name, "\u202e\a") {
			t.Fatalf("believed %q", got)
		}
	}
	if len(seen) != 2 || seen[d.ownPin()] {
		t.Fatalf("a stranger can recognize this device: %v", seen)
	}
	if got := d.aboutPeer(context.Background(), address, strings.Repeat("b", 64)); got != (nearbyAbout{}) || len(seen) != 2 {
		t.Fatalf("asked a device with another identity: %v", got)
	}
}
