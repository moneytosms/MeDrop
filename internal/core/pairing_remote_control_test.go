package core

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func launchRemotePairTestDaemon(t *testing.T, bind, name string) *testDaemon {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	dir := t.TempDir()
	go func() { done <- Run(ctx, dir, bind, name) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("daemon shutdown: %v", err)
			}
		case <-time.After(8 * time.Second):
			t.Error("daemon stop timed out")
		}
	})
	for now := time.Now(); time.Since(now) < 6*time.Second; {
		a, ae := os.ReadFile(filepath.Join(dir, "control.addr"))
		k, ke := os.ReadFile(filepath.Join(dir, "control.token"))
		if ae == nil && ke == nil {
			d := &testDaemon{dir: dir, addr: string(a), token: string(k)}
			d.status = getStatus(t, d)
			return d
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("daemon control did not start")
	return nil
}

func TestRemotePairControlRejectsDefaultListener(t *testing.T) {
	a := launchRemotePairTestDaemon(t, "127.0.0.1:0", "loopback fixture")
	post(t, a, "/v1/pair/remote/start", map[string]any{"allow_private_listener": false}, 400)
	post(t, a, "/v1/pair/remote/start", map[string]any{"allow_private_listener": true}, 400)
	post(t, a, "/v1/pair/remote/redeem", map[string]any{"allow_private_connection": true, "offer_card": "invalid"}, 400)
	if code, _ := callControl(&testDaemon{addr: a.addr}, http.MethodPost, "/v1/pair/remote/start", nil); code != 403 {
		t.Fatal("remote pairing control accepted without local auth")
	}
}

func TestRemotePairControlTwoDevicesNoImplicitTrust(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Skip("no local private interface")
	}
	bind := ""
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err != nil || !p.Addr().Is4() {
			continue
		}
		b, err := remotePairBind(net.JoinHostPort(p.Addr().String(), "0"))
		if err != nil {
			continue
		}
		probe, err := net.Listen("tcp", b)
		if err != nil {
			continue
		}
		_ = probe.Close()
		bind = b
		break
	}
	if bind == "" {
		t.Skip("no locally bindable private IPv4 address")
	}
	issuer := launchRemotePairTestDaemon(t, bind, "issuer fixture")
	claimant := launchRemotePairTestDaemon(t, bind, "claimant fixture")
	post(t, issuer, "/v1/pair/remote/start", map[string]any{"allow_private_listener": false}, 400)
	raw := post(t, issuer, "/v1/pair/remote/start", map[string]any{"allow_private_listener": true, "ttl_seconds": 30}, 201)
	var offer remotePairingOfferView
	if json.Unmarshal(raw, &offer) != nil || offer.Card == "" || offer.ID == "" {
		t.Fatal("invalid creation receipt")
	}
	post(t, issuer, "/v1/pair/remote/start", map[string]any{"allow_private_listener": true}, 409)
	post(t, claimant, "/v1/pair/remote/redeem", map[string]any{"allow_private_connection": false, "offer_card": offer.Card}, 400)
	raw = post(t, claimant, "/v1/pair/remote/redeem", map[string]any{"allow_private_connection": true, "offer_card": offer.Card}, 200)
	var v remotePairingStatusView
	if json.Unmarshal(raw, &v) != nil || v.Peer == nil || v.Peer.Fingerprint != issuer.status.Fingerprint {
		t.Fatal("claimant missing exact issuer")
	}
	query := map[string]string{"id": offer.ID}
	raw = post(t, issuer, "/v1/pair/remote/status", query, 200)
	if strings.Contains(string(raw), offer.Code) {
		t.Fatal("status leaked pairing code")
	}
	v = remotePairingStatusView{}
	if json.Unmarshal(raw, &v) != nil || v.Peer == nil || v.Peer.Fingerprint != claimant.status.Fingerprint {
		t.Fatal("issuer missing exact claimant")
	}
	for _, d := range []*testDaemon{issuer, claimant} {
		code, raw := callControl(d, "GET", "/v1/peers", nil)
		var peers []Peer
		if code != 200 || json.Unmarshal(raw, &peers) != nil || len(peers) != 0 {
			t.Fatal("claim changed trust")
		}
	}
	post(t, claimant, "/v1/pair/remote/redeem", map[string]any{"allow_private_connection": true, "offer_card": offer.Card}, 409)
	post(t, issuer, "/v1/pair/remote/cancel", query, 204)
	post(t, issuer, "/v1/pair/remote/status", query, 404)
}
