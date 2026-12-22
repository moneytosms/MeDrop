package core

import (
	"deviceshare/internal/routepolicy"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeRoutePolicyBlocksPairedTransfersAndProbe(t *testing.T) {
	policy, err := routepolicy.Parse("0.0.0.0/0,::/0", "127.0.0.0/8,::1/128")
	if err != nil {
		t.Fatal(err)
	}
	a, b := startDaemonPairWithPolicy(t, policy)
	// Pairing and authenticated control remain usable independently of outbound policy.
	code, raw := callControl(a, "GET", "/v1/status", nil)
	var status map[string]string
	if code != 200 || json.Unmarshal(raw, &status) != nil || status["fingerprint"] != a.status.Fingerprint || len(status) != 3 {
		t.Fatalf("legacy status %d %s", code, raw)
	}
	code, raw = callControl(a, "GET", "/v1/networks/outbound-policy", nil)
	var view routepolicy.View
	if code != 200 || json.Unmarshal(raw, &view) != nil || !view.Active || len(view.Allow) != 2 || len(view.Block) != 2 {
		t.Fatalf("policy %d %s", code, raw)
	}
	unauthorized := *a
	unauthorized.token = "invalid"
	if code, _ := callControl(&unauthorized, "GET", "/v1/networks/outbound-policy", nil); code != 401 && code != 403 {
		t.Fatalf("unauthenticated policy: %d", code)
	}
	code, raw = callControl(b, "GET", "/v1/networks/outbound-policy", nil)
	var zero routepolicy.View
	if code != 200 || json.Unmarshal(raw, &zero) != nil || zero.Active || zero.Allow == nil || zero.Block == nil || len(zero.Allow) != 0 || len(zero.Block) != 0 {
		t.Fatalf("default policy %d %s", code, raw)
	}
	code, raw = callControl(b, "GET", "/v1/status", nil)
	status = nil
	if code != 200 || json.Unmarshal(raw, &status) != nil || len(status) != 3 || status["fingerprint"] != b.status.Fingerprint {
		t.Fatalf("legacy default status %d %s", code, raw)
	}
	// Add a DNS alias of the same actual destination to exercise retry/fallback.
	peer := b.status
	_, port, ok := strings.Cut(peer.Address, ":")
	if !ok {
		t.Fatal("test peer address")
	}
	peer.Endpoints = []string{"localhost:" + port}
	post(t, a, "/v1/peers", peer, 200)
	var obs peerObservation
	if json.Unmarshal(post(t, a, localReachabilityPath, map[string]string{"peer": "B", "target_fingerprint": b.status.Fingerprint}, 200), &obs) != nil ||
		obs.LastSeen != nil || len(obs.Routes) != 2 || obs.Routes[0].Status != "not_probed" || obs.Routes[1].Status != "not_probed" {
		t.Fatalf("probe %+v", obs)
	}
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	file := filepath.Join(src, "sample.txt")
	mustWriteFile(t, file, "not transferred")
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst})
	if code, _, raw := runSyncAPI(a, SyncRequest{Peer: "B", Grant: "docs", Source: src}); code == 200 {
		t.Fatalf("blocked sync succeeded: %s", raw)
	}
	mustNotExist(t, filepath.Join(dst, "sample.txt"))
	post(t, b, "/v1/clipboard/offer", map[string]string{"peer": "A", "format": "text", "text": "retained offer"}, 200)
	post(t, a, "/v1/clipboard/pull", map[string]string{"peer": "B"}, 502)
	post(t, a, "/v1/send", map[string]any{"peer": "B", "paths": []string{file}}, 202)
	limit := time.Now().Add(5 * time.Second)
	tried := false
	for time.Now().Before(limit) {
		code, raw := callControl(a, "GET", "/v1/queue", nil)
		var jobs []Job
		if code != 200 || json.Unmarshal(raw, &jobs) != nil {
			t.Fatalf("queue %d %s", code, raw)
		}
		for _, job := range jobs {
			if job.Status == "complete" {
				t.Fatal("forbidden delivery")
			}
			if job.Attempts > 0 {
				tried = true
			}
		}
		if tried {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !tried {
		t.Fatal("queue never attempted blocked route")
	}
	code, raw = callControl(b, "GET", "/v1/inbox", nil)
	var items []Item
	if code != 200 || json.Unmarshal(raw, &items) != nil || len(items) != 0 {
		t.Fatalf("forbidden data received: %d %s", code, raw)
	}
	// Restriction is outbound only; unrestricted B may still send to A.
	post(t, b, "/v1/send", map[string]any{"peer": "A", "kind": "text", "text": "unrestricted reverse"}, 202)
	limit = time.Now().Add(5 * time.Second)
	for time.Now().Before(limit) {
		code, raw = callControl(a, "GET", "/v1/inbox", nil)
		if code == 200 && json.Unmarshal(raw, &items) == nil && len(items) == 1 {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("unrestricted reverse transfer failed")
}
