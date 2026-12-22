package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTrayProjectionAndExactPause(t *testing.T) {
	pin := strings.Repeat("b", 64)
	revision := strings.Repeat("a", 64)
	next := strings.Repeat("c", 64)
	now := time.Now().UTC()
	var mu sync.Mutex
	currentRevision := revision
	paused := false
	failReceipt := false
	staleOnReview := false
	statusReads := 0
	var writes atomic.Int32
	policy := func() map[string]any {
		return map[string]any{"auto_sync": true, "paused": paused, "target_eligible": true, "explicit_text_source": true, "explicit_source_excluded": false, "peer": "lab", "fingerprint": pin, "runtime": "not_implemented", "runtime_reason": "source_provenance_unavailable", "review_revision": currentRevision}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/status":
			_ = json.NewEncoder(w).Encode(map[string]string{"fingerprint": pin, "name": "private identity"})
		case "GET /v1/queue":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"status": "sending", "created": now, "text": "test private body", "paths": []string{"/private/path"}},
				{"status": "queued", "created": now}, {"status": "paused", "created": now}, {"status": "complete", "created": now}, {"status": "failed", "created": now.Add(-48 * time.Hour)},
			})
		case "GET /v1/incoming":
			_ = json.NewEncoder(w).Encode([]desktopIncomingNotice{{ID: revision, Peer: "lab", Fingerprint: pin, TransferKey: pin + "-job-1", Name: "test private name", Kind: "file", Digest: pin, Size: 1, ConflictPolicy: "reject", State: "pending", Expires: now.Add(time.Minute)}})
		case "POST /v1/clipboard/auto":
			var request map[string]string
			if json.NewDecoder(r.Body).Decode(&request) != nil || len(request) != 1 || request["action"] != "status" {
				t.Error("status mutated policy")
			}
			statusReads++
			if staleOnReview && statusReads >= 2 {
				currentRevision = next
			}
			_ = json.NewEncoder(w).Encode(policy())
		case "POST /v1/clipboard/auto/reviewed":
			writes.Add(1)
			var request map[string]string
			if json.NewDecoder(r.Body).Decode(&request) != nil || len(request) != 4 || request["action"] != "pause-target" || request["peer"] != "lab" || request["fingerprint"] != pin || request["review_revision"] != revision {
				t.Error("pause omitted exact reviewed target/revision")
			}
			if !failReceipt {
				paused = true
				currentRevision = next
			}
			_ = json.NewEncoder(w).Encode(policy())
		default:
			t.Error("unexpected tray route")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	result := a.traySnapshot(t.Context(), now)
	if !result.DaemonOnline || result.Transfers == nil || *result.Transfers != (trayQueueSummary{Active: 1, Queued: 1, Paused: 1, RecentFinished: 1}) ||
		result.PendingIncoming == nil || *result.PendingIncoming != 1 || result.PauseTarget == nil || result.PauseTarget.Fingerprint != pin || result.PauseTarget.Revision != revision {
		t.Fatalf("tray projection incorrect: %+v", result)
	}
	raw, _ := json.Marshal(result)
	for _, secret := range []string{"test private body", "/private/path", "private identity", "test private name", "desktop-fixture-token"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("tray disclosed private data")
		}
	}
	if writes.Load() != 0 {
		t.Fatal("tray status mutated policy")
	}
	if _, err := a.pauseTrayTarget(pin, next); err == nil || writes.Load() != 0 {
		t.Fatal("stale revision accepted")
	}
	mu.Lock()
	statusReads = 0
	staleOnReview = true
	mu.Unlock()
	if _, err := a.pauseTrayTarget(pin, revision); err == nil || writes.Load() != 0 {
		t.Fatal("policy changed between status and review")
	}
	mu.Lock()
	staleOnReview = false
	currentRevision = revision
	failReceipt = true
	mu.Unlock()
	if _, err := a.pauseTrayTarget(pin, revision); err == nil || writes.Load() != 1 {
		t.Fatal("unconfirmed pause accepted")
	}
	mu.Lock()
	failReceipt = false
	mu.Unlock()
	if receipt, err := a.pauseTrayTarget(pin, revision); err != nil || receipt.State != "paused" || writes.Load() != 2 {
		t.Fatal("exact pause failed", err)
	}
	result = a.traySnapshot(t.Context(), now)
	if result.PauseTarget != nil {
		t.Fatal("paused policy still actionable")
	}
	if writes.Load() != 2 {
		t.Fatal("status repeated pause")
	}
}

func TestTrayOfflineHasNoStaleFields(t *testing.T) {
	a := &App{state: t.TempDir()}
	got := a.traySnapshot(t.Context(), time.Now())
	if got.DaemonOnline || got.Transfers != nil || got.PendingIncoming != nil || got.PauseTarget != nil {
		t.Fatal("offline status was misleading")
	}
	if !(&App{openInbox: true}).OpenInboxOnLaunch() {
		t.Fatal("inbox launch flag lost")
	}
	if (&App{}).OpenInboxOnLaunch() {
		t.Fatal("normal launch opened inbox")
	}
}
