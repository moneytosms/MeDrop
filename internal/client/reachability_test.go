package client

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
)

func TestProbePeerReachabilityExactReview(t *testing.T) {
	pin := strings.Repeat("a", 64)
	now := time.Now().UTC()
	lat := int64(1)
	row := PeerObservation{Peer: "desk", Fingerprint: pin, Status: "reachable", ObservedAt: now, LastSeen: &now, Routes: []RouteObservation{{Endpoint: "127.0.0.1:47101", Status: "reachable", ObservedAt: now, LatencyMS: &lat}}}
	var calls atomic.Int32
	var bad atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/networks/reachability" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("wrong local route")
		}
		switch r.Method {
		case http.MethodPost:
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 2 || q["peer"] != "desk" || q["target_fingerprint"] != pin {
				t.Error("incorrect reviewed probe")
			}
			if bad.Load() {
				v := row
				v.Fingerprint = strings.Repeat("f", 64)
				_ = json.NewEncoder(w).Encode(v)
			} else {
				_ = json.NewEncoder(w).Encode(row)
			}
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode([]PeerObservation{row})
		default:
			t.Error("unexpected method")
		}
	}))
	defer server.Close()
	state := t.TempDir()
	for key, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "secret"} {
		if err := os.WriteFile(filepath.Join(state, key), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ProbePeerReachability(t.Context(), state, "desk", "wrong"); err == nil || calls.Load() != 0 {
		t.Fatal("invalid pin contacted daemon")
	}
	got, err := ProbePeerReachability(t.Context(), state, "desk", pin)
	if err != nil || got.Status != "reachable" || got.LastSeen == nil {
		t.Fatalf("valid observation: %v", err)
	}
	rows, err := ReadPeerReachability(t.Context(), state)
	if err != nil || len(rows) != 1 || rows[0].Fingerprint != pin {
		t.Fatalf("read cache: %v", err)
	}
	bad.Store(true)
	if _, err := ProbePeerReachability(t.Context(), state, "desk", pin); err == nil {
		t.Fatal("mismatched pin response accepted")
	}
}

func TestReachabilityObservationRequiresSameViewedPeerAndRoutes(t *testing.T) {
	pin := strings.Repeat("a", 64)
	peer := NetworkPeer{Name: "desk", Fingerprint: pin, Address: "127.0.0.1:47101", Endpoints: []string{"192.168.1.2:47101", "127.0.0.1:47101"}}
	v := PeerObservation{Peer: peer.Name, Fingerprint: pin, Routes: []RouteObservation{{Endpoint: peer.Address}, {Endpoint: "192.168.1.2:47101"}}}
	if !observationMatchesPeer(v, peer) {
		t.Fatal("exact view rejected")
	}
	replaced := peer
	replaced.Fingerprint = strings.Repeat("b", 64)
	if observationMatchesPeer(v, replaced) {
		t.Fatal("observation retargeted to replaced identity")
	}
	replaced = peer
	replaced.Endpoints = []string{"192.168.1.3:47101"}
	if observationMatchesPeer(v, replaced) {
		t.Fatal("observation retargeted to changed route list")
	}
}
