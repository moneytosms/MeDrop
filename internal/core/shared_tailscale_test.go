package core

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/discovery"
)

func TestSharedTailscaleGrantedPinnedNoTrustMutation(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX fixture")
	}
	bin := t.TempDir()
	count := filepath.Join(bin, "invocations")
	script := "#!/bin/sh\n[ \"$1\" = status ] && [ \"$2\" = --json ] || exit 1\nprintf x >> '" + count + "'\nprintf '%s' '{\"BackendState\":\"Running\",\"Peer\":{\"key-not-shared\":{\"HostName\":\"Laptop\",\"Online\":true,\"TailscaleIPs\":[\"100.64.23.9\",\"fd7a:115c:a1e0::9\",\"8.8.8.8\"]}}}'\n"
	if e := os.WriteFile(filepath.Join(bin, "tailscale"), []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", bin)
	a, b := startDaemonPair(t)
	q := map[string]string{"peer": "B", "target_fingerprint": b.status.Fingerprint}
	_, before := callControl(a, "GET", "/v1/peers", nil)
	post(t, a, localTailscaleFromPeerPath, q, 502)
	if _, err := os.Stat(count); !os.IsNotExist(err) {
		t.Fatal("remote request launched provider tooling without local authorization")
	}
	grant := map[string]any{"peer": "A", "fingerprint": a.status.Fingerprint, "enabled": true}
	unauth := *b
	unauth.token = "invalid"
	raw, _ := json.Marshal(grant)
	if code, _ := callControl(&unauth, "POST", localTailscaleGrantsPath, raw); code != 403 {
		t.Fatal("grant accepted unauthenticated", code)
	}
	post(t, b, localTailscaleGrantsPath, map[string]any{"peer": "A", "fingerprint": strings.Repeat("0", 64), "enabled": true}, 409)
	post(t, b, localTailscaleGrantsPath, grant, 200)
	var v discovery.TailscaleInventory
	data := post(t, a, localTailscaleFromPeerPath, q, 200)
	if json.Unmarshal(data, &v) != nil || !v.Available || len(v.Candidates) != 1 || v.Candidates[0].Address != "100.64.23.9:49821" || strings.Contains(string(data), "key-not-shared") || strings.Contains(string(data), "8.8.8.8") {
		t.Fatal(string(data))
	}
	if raw, err := os.ReadFile(count); err != nil || string(raw) != "x" {
		t.Fatalf("peer started another CLI call: %q %v", raw, err)
	}
	_, after := callControl(a, "GET", "/v1/peers", nil)
	if !bytes.Equal(before, after) {
		t.Fatal("trust mutated")
	}
	grant["enabled"] = false
	post(t, b, localTailscaleGrantsPath, grant, 200)
	post(t, a, localTailscaleFromPeerPath, q, 502)
	grant["enabled"] = true
	post(t, b, localTailscaleGrantsPath, grant, 200)
	post(t, b, "/v1/revoke", a.status, 200)
	post(t, b, "/v1/peers", a.status, 200)
	post(t, a, localTailscaleFromPeerPath, q, 502)
}

func TestSharedTailscaleOldAndMalformedPeer(t *testing.T) {
	a, b := startDaemonPair(t)
	cert, err := identity(b.dir)
	if err != nil {
		t.Fatal(err)
	}
	var malformed syncatomic.Bool
	fake := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if malformed.Load() {
			_, _ = w.Write([]byte(`{"candidates":[{"name":"Bad","address":"8.8.8.8:49821"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	fake.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert}
	fake.StartTLS()
	defer fake.Close()
	p := b.status
	p.Address = strings.TrimPrefix(fake.URL, "https://")
	p.Endpoints = nil
	post(t, a, "/v1/peers", p, 200)
	q := map[string]string{"peer": "B", "target_fingerprint": p.Fingerprint}
	post(t, a, localTailscaleFromPeerPath, q, 502)
	malformed.Store(true)
	post(t, a, localTailscaleFromPeerPath, q, 502)
	post(t, a, localTailscaleFromPeerPath, map[string]string{"peer": "B", "target_fingerprint": strings.Repeat("0", 64)}, 409)
}
func TestSharedTailscaleSnapshotExpires(t *testing.T) {
	now := time.Unix(100, 0)
	cache := tailscaleInventoryCache{refreshed: now, result: discovery.TailscaleInventory{Available: true, Candidates: []discovery.TailscaleCandidate{{Candidate: discovery.Candidate{Name: "Peer", Address: "100.64.0.1:49821"}}}}}
	if !cache.sharedSnapshot(now).Available || cache.sharedSnapshot(now.Add(20*time.Second)).Available {
		t.Fatal("snapshot failed expiry")
	}
}
