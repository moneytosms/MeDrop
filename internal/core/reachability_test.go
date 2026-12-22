package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

func TestReachabilityPairedExactRoutesAndObservedSeen(t *testing.T) {
	a, b := startDaemonPair(t)
	status := func() []peerObservation {
		t.Helper()
		code, raw := callControl(a, "GET", localReachabilityPath, nil)
		var rows []peerObservation
		if code != 200 || json.Unmarshal(raw, &rows) != nil || rows == nil {
			t.Fatalf("status %d: %s", code, raw)
		}
		return rows
	}
	if len(status()) != 0 {
		t.Fatal("cache populated without explicit probe")
	}
	probe := func(pin string, want int) peerObservation {
		t.Helper()
		var v peerObservation
		raw := post(t, a, localReachabilityPath, map[string]string{"peer": "B", "target_fingerprint": pin}, want)
		if want == 200 && json.Unmarshal(raw, &v) != nil {
			t.Fatal("invalid observation")
		}
		return v
	}
	var requests syncatomic.Int32
	fakeCert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fake := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(204) }))
	fake.TLS = &tls.Config{Certificates: []tls.Certificate{fakeCert}, MinVersion: tls.VersionTLS13}
	fake.StartTLS()
	defer fake.Close()
	selected := b.status
	selected.Address = strings.TrimPrefix(fake.URL, "https://")
	selected.Endpoints = []string{b.status.Address, "8.8.8.8:443", "example.com:443"}
	post(t, a, "/v1/peers", selected, 200)
	probe(strings.Repeat("f", 64), 409)
	if len(status()) != 0 || requests.Load() != 0 {
		t.Fatal("wrong pin caused probe")
	}
	obs := probe(b.status.Fingerprint, 200)
	if obs.Peer != "B" || obs.Fingerprint != b.status.Fingerprint || obs.LastSeen == nil || obs.Status != "reachable" || obs.Stale || len(obs.Routes) != 4 ||
		obs.Routes[0].Status != "auth_mismatch" || obs.Routes[1].Status != "reachable" || obs.Routes[2].Status != "not_probed" || obs.Routes[3].Status != "not_probed" || requests.Load() != 0 {
		t.Fatalf("wrong observation: %+v", obs)
	}
	if rows := status(); len(rows) != 1 || rows[0].Status != "reachable" || rows[0].LastSeen == nil {
		t.Fatal("cache missing")
	}
	code, raw := callControl(a, "GET", "/v1/peers", nil)
	var peers []Peer
	if code != 200 || json.Unmarshal(raw, &peers) != nil || len(peers) != 1 || !reflect.DeepEqual(peers[0], selected) {
		t.Fatal("probe changed route or trust")
	}
	for _, peer := range []*testDaemon{a, b} {
		for _, route := range []string{"/v1/queue", "/v1/inbox"} {
			if code, raw := callControl(peer, "GET", route, nil); code != 200 || string(bytes.TrimSpace(raw)) != "[]" {
				t.Fatal("probe transferred content")
			}
		}
	}
	post(t, b, "/v1/revoke", a.status, 200)
	after := probe(b.status.Fingerprint, 200)
	if after.Status == "reachable" || after.LastSeen == nil || !after.LastSeen.Equal(*obs.LastSeen) {
		t.Fatalf("revoked peer incorrectly reachable or seen updated: %+v", after)
	}
	// Explicit local peer edit invalidates cache immediately, even same pin.
	post(t, a, "/v1/peers", selected, 200)
	if len(status()) != 0 {
		t.Fatal("stale cache retained across peer edit")
	}
	unauth := *a
	unauth.token = "invalid"
	if code, _ := callControl(&unauth, "GET", localReachabilityPath, nil); code != 403 {
		t.Fatal("unauthenticated cache")
	}
}

func TestReachabilityLiteralOnlyAndOfflineClassifier(t *testing.T) {
	for ep, want := range map[string]bool{
		"127.0.0.1:47101": true, "[::1]:47101": true, "192.168.1.10:47101": true, "100.64.0.2:47101": true, "[fd00::1]:47101": true,
		"8.8.8.8:443": false, "example.com:443": false, "0.0.0.0:47101": false, "[::]:47101": false, "[fe80::1]:47101": false,
		"[fe80::1%nonexistent-nic]:47101": false, "127.0.0.1:0": false,
	} {
		if permittedProbeEndpoint(ep) != want {
			t.Errorf("%s: got %v", ep, !want)
		}
	}
	called := false
	dial := func(context.Context, string, string) (net.Conn, error) {
		called = true
		return nil, errors.New("fixture network unreachable")
	}
	pin := strings.Repeat("a", 64)
	if got := probeReachabilityEndpoint(t.Context(), "8.8.8.8:443", pin, tls.Certificate{}, dial); got.Status != "not_probed" || called {
		t.Fatal("public address dialed")
	}
	if got := probeReachabilityEndpoint(t.Context(), "127.0.0.1:47101", pin, tls.Certificate{}, dial); got.Status != "offline" || !called {
		t.Fatal("dial failure classification")
	}
}

func TestReachabilityCacheBoundAndStaleObservation(t *testing.T) {
	d := &daemon{data: db{Peers: map[string]Peer{}}}
	for i := 0; i < reachabilityCacheLimit+3; i++ {
		name := fmt.Sprint("fixture-", i)
		pin := fingerprint([]byte(name))
		d.data.Peers[name] = Peer{Name: name, Fingerprint: pin, Address: "8.8.8.8:443"}
		body, _ := json.Marshal(map[string]string{"peer": name, "target_fingerprint": pin})
		w := httptest.NewRecorder()
		d.controlReachability(w, httptest.NewRequest("POST", localReachabilityPath, bytes.NewReader(body)))
		if w.Code != 200 || len(d.reachability) > reachabilityCacheLimit {
			t.Fatal("unbounded cache")
		}
	}
	now := time.Now()
	for name, entry := range d.reachability {
		entry.observation.ObservedAt = now.Add(-time.Minute)
		d.reachability[name] = entry
	}
	rows := d.reachabilitySnapshotLocked(now)
	if len(rows) != reachabilityCacheLimit {
		t.Fatal("cache lost bounded entries")
	}
	for _, row := range rows {
		if !row.Stale || row.Status != "unknown" {
			t.Fatal("stale observation claimed current")
		}
	}
	for name := range d.reachability {
		d.invalidateReachabilityLocked(name)
		break
	}
	if len(d.reachabilitySnapshotLocked(now)) != reachabilityCacheLimit-1 {
		t.Fatal("peer invalidation retained cache")
	}
	if len(d.reachabilitySnapshotLocked(now.Add(11*time.Minute))) != 0 || len(d.reachability) != 0 {
		t.Fatal("expired cache retained")
	}
}

// An actual committed block must remove its cached observation immediately,
// not merely disappear from the filtered status projection. Failed or stale
// block attempts must leave both the observation and generation unchanged.
func TestReachabilityCacheInvalidatedOnlyOnCommittedBlock(t *testing.T) {
	dir := t.TempDir()
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a := Peer{Name: "A", Fingerprint: strings.Repeat("a", 64), Address: "127.0.0.1:1"}
	b := Peer{Name: "B", Fingerprint: strings.Repeat("b", 64), Address: "127.0.0.1:2"}
	initial := db{Peers: map[string]Peer{a.Name: a, b.Name: b}}
	normalizeLoadedDB(&initial)
	if err = st.save(initial); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	entry := func(p Peer) reachabilityCacheEntry {
		return reachabilityCacheEntry{peer: p, observation: peerObservation{Peer: p.Name, Fingerprint: p.Fingerprint, ObservedAt: now, Status: "reachable", LastSeen: &now}}
	}
	d := &daemon{dir: dir, store: st, data: initial, reachabilityGeneration: 7, reachability: map[string]reachabilityCacheEntry{a.Name: entry(a), b.Name: entry(b)}}
	block := func(name, pin string) int {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"name": name, "fingerprint": pin})
		w := httptest.NewRecorder()
		d.control(w, httptest.NewRequest(http.MethodPost, "/v1/peers/block", bytes.NewReader(raw)), Peer{})
		return w.Code
	}
	if code := block(a.Name, b.Fingerprint); code != 409 || len(d.reachability) != 2 || d.reachabilityGeneration != 7 {
		t.Fatalf("stale block changed observation: %d", code)
	}
	if code := block(a.Name, a.Fingerprint); code != 200 {
		t.Fatalf("block %d", code)
	}
	if _, ok := d.reachability[a.Name]; ok || len(d.reachability) != 1 || d.reachabilityGeneration != 8 || !reflect.DeepEqual(d.reachability[b.Name], entry(b)) {
		t.Fatal("committed block retained cached identity or removed unrelated observation")
	}
	// Failure to persist the next block must not invalidate the old review.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if code := block(b.Name, b.Fingerprint); code != 500 || len(d.reachability) != 1 || d.reachabilityGeneration != 8 || !reflect.DeepEqual(d.reachability[b.Name], entry(b)) || d.data.Peers[b.Name].Fingerprint != b.Fingerprint {
		t.Fatalf("failed block invalidated observation or trust: %d", code)
	}
}
