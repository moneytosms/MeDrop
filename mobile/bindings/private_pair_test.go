package bindings

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/paircard"
)

func TestPrivatePairBindingsRequireExplicitConsentAndKeepTrustSeparate(t *testing.T) {
	const id = "ABCDEFGHIJKLMNOPQRSTUVWX"
	const code = "ABCDE-FG234"
	at := time.Now().Add(time.Minute).Truncate(time.Second).UTC()
	peer := paircard.Card{Name: "Fixture", Address: "192.168.1.22:9876", Fingerprint: strings.Repeat("a", 64)}
	wire, err := paircard.EncodeRemoteOffer(paircard.RemoteOfferCard{Identity: peer, ClaimAddress: "192.168.1.22:9877", Code: code, ExpiresAt: at})
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	var failed atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var payload map[string]any
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture" || json.NewDecoder(r.Body).Decode(&payload) != nil {
			t.Error("unexpected binding request")
		}
		if failed.Load() {
			http.Error(w, wire, 409)
			return
		}
		switch r.URL.Path {
		case "/v1/pair/remote/start":
			if payload["allow_private_listener"] != true || payload["ttl_seconds"] != float64(180) {
				t.Error("missing explicit listener consent")
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(privatePairOffer{ID: id, Card: wire, Code: code, Expires: at})
		case "/v1/pair/remote/redeem":
			if payload["allow_private_connection"] != true || payload["offer_card"] != wire {
				t.Error("missing explicit connection consent")
			}
			_ = json.NewEncoder(w).Encode(privatePairStatus{Status: "verify_fingerprints_on_both_devices", Peer: &peer})
		case "/v1/pair/remote/status":
			if payload["id"] != id {
				t.Error("wrong pending offer")
			}
			_ = json.NewEncoder(w).Encode(privatePairStatus{Status: "waiting", Expires: at})
		case "/v1/pair/remote/cancel":
			if payload["id"] != id {
				t.Error("wrong canceled offer")
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Error("binding attempted a trust write or wrong route")
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	session := &Session{state: state}
	inspect, err := InspectPrivatePairCard(wire)
	if err != nil || !strings.Contains(inspect, peer.Fingerprint) || strings.Contains(inspect, code) || strings.Contains(inspect, "9877") {
		t.Fatalf("unsafe preview %q (%v)", inspect, err)
	}
	if _, err := InspectPairCard(wire); err == nil {
		t.Fatal("v3 fell through manual pairing")
	}
	manual, err := paircard.Encode(peer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InspectPrivatePairCard(manual); err == nil {
		t.Fatal("manual QR fell through private inspection")
	}
	if _, err := session.StartPrivatePairing(false); err == nil {
		t.Fatal("accepted implicit listener")
	}
	if _, err := session.RedeemPrivatePairing(wire, false); err == nil {
		t.Fatal("accepted implicit connection")
	}
	if _, err := session.RedeemPrivatePairing("https://example.com", true); err == nil {
		t.Fatal("accepted invalid draft")
	}
	if _, err := session.PrivatePairingStatus("../peers"); err == nil {
		t.Fatal("accepted invalid status ID")
	}
	if err := session.CancelPrivatePairing(""); err == nil {
		t.Fatal("accepted invalid cancel ID")
	}
	if _, err := session.Call("POST", "pair/remote/start", "{}"); err == nil {
		t.Fatal("generic bridge unexpectedly widened")
	}
	if requests.Load() != 0 {
		t.Fatal("invalid input reached daemon")
	}
	if got, err := session.StartPrivatePairing(true); err != nil || !strings.Contains(got, id) {
		t.Fatalf("start: %v", err)
	}
	if got, err := session.RedeemPrivatePairing(wire, true); err != nil || !strings.Contains(got, "verify_fingerprints_on_both_devices") {
		t.Fatalf("redeem: %v", err)
	}
	if got, err := session.PrivatePairingStatus(id); err != nil || !strings.Contains(got, "waiting") {
		t.Fatalf("status: %v", err)
	}
	if err := session.CancelPrivatePairing(id); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 4 {
		t.Fatalf("expected four explicit operations, got %d", requests.Load())
	}
	failed.Store(true)
	if _, err := session.RedeemPrivatePairing(wire, true); err == nil || strings.Contains(err.Error(), code) || strings.Contains(err.Error(), "deviceshare:") {
		t.Fatal("raw pairing error escaped")
	}
}
