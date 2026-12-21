package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPrivatePairingBridgeRequiresConsentAndDoesNotGrantTrust(t *testing.T) {
	const id = "ABCDEFGHIJKLMNOPQRSTUVWX"
	const card = "deviceshare://pair?v=3&code=ABCDE-FG234"
	requests := make(chan string, 8)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Path
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Error("unexpected request")
		}
		var q map[string]any
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Error("invalid request shape")
		}
		switch r.URL.Path {
		case "/v1/pair/remote/start":
			if q["allow_private_listener"] != true || q["ttl_seconds"] != float64(180) || q["show_qr"] != true {
				t.Error("missing explicit listener consent")
			}
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(PrivatePairingOffer{ID: id, Card: card, Code: "ABCDE-FG234", Expires: time.Now().Add(time.Minute), QRPNG: "iVBORw0KGgo="})
		case "/v1/pair/remote/status", "/v1/pair/remote/redeem":
			if r.URL.Path == "/v1/pair/remote/status" && q["id"] != id {
				t.Error("wrong ID")
			}
			if r.URL.Path == "/v1/pair/remote/redeem" && (q["allow_private_connection"] != true || q["offer_card"] != card) {
				t.Error("missing explicit connection consent")
			}
			_ = json.NewEncoder(w).Encode(PrivatePairingStatus{Status: "verify_fingerprints_on_both_devices", Peer: &PairCardPreview{Name: "Fixture", Address: "192.168.1.2:8888", Fingerprint: strings.Repeat("a", 64)}, Expires: time.Now().Add(time.Minute)})
		case "/v1/pair/remote/cancel":
			if q["id"] != id {
				t.Error("wrong ID")
			}
			w.WriteHeader(204)
		default:
			t.Error("unrelated request or attempted trust mutation")
		}
	}))
	defer s.Close()
	app := daemonFixture(t, strings.TrimPrefix(s.URL, "http://"))
	if _, err := app.StartPrivatePairing(false); err == nil {
		t.Fatal("start accepted without consent")
	}
	if _, err := app.RedeemPrivatePairing(card, false); err == nil {
		t.Fatal("redeem accepted without consent")
	}
	if _, err := app.PrivatePairingStatus("../peers"); err == nil {
		t.Fatal("invalid status ID")
	}
	if len(requests) != 0 {
		t.Fatal("implicit request")
	}
	offer, err := app.StartPrivatePairing(true)
	if err != nil || offer.ID != id || offer.QRPNG != "iVBORw0KGgo=" {
		t.Fatal("explicit start failed", err)
	}
	v, err := app.RedeemPrivatePairing(card, true)
	if err != nil || v.Peer == nil || len(v.Peer.Fingerprint) != 64 {
		t.Fatal("no full pending peer", err)
	}
	if _, err = app.PrivatePairingStatus(id); err != nil {
		t.Fatal(err)
	}
	if err = app.CancelPrivatePairing(id); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 4 {
		t.Fatal("unexpected extra request")
	}
}

func TestPrivatePairingBridgeDoesNotEchoDaemonSecrets(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(409)
		_, _ = io.WriteString(w, "fixture-secret-code")
	}))
	defer s.Close()
	app := daemonFixture(t, strings.TrimPrefix(s.URL, "http://"))
	if _, err := app.RedeemPrivatePairing("deviceshare://pair?v=3", true); err == nil || strings.Contains(err.Error(), "fixture-secret-code") {
		t.Fatal("unsafe daemon error")
	}
}
