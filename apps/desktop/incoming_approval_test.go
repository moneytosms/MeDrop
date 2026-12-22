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

func TestDesktopIncomingExactApprovalAndReceipt(t *testing.T) {
	pin := strings.Repeat("b", 64)
	item := desktopIncomingNotice{ID: strings.Repeat("a", 64), Peer: "lab", Fingerprint: pin, TransferKey: pin + "-job-1", Name: "file\nname", Relative: "folder/file", Kind: "file", Digest: strings.Repeat("d", 64), Size: 9007199254740993, ConflictPolicy: "replace", ReceivingDirectory: "/tmp/received", PreserveTimes: true, State: "pending", Expires: time.Now().Add(time.Minute).UTC()}
	var mu sync.Mutex
	var posts atomic.Int32
	malformed := false
	wrongReceipt := false
	wrongStatus := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/incoming":
			if malformed {
				w.Write([]byte("null"))
				return
			}
			_ = json.NewEncoder(w).Encode([]desktopIncomingNotice{item})
		case "POST /v1/incoming/decision":
			posts.Add(1)
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 2 || body["id"] != item.ID || body["action"] != "approve" {
				t.Error("decision was not exact")
			}
			id := item.ID
			if wrongReceipt {
				id = strings.Repeat("f", 64)
			}
			if wrongStatus {
				w.WriteHeader(http.StatusAccepted)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"id": id, "state": "approved"})
		default:
			t.Error("unexpected route")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	views, err := a.IncomingRequests()
	if err != nil || len(views) != 1 || views[0].Size != "9007199254740993" || strings.Contains(views[0].Name, "\n") {
		t.Fatal("view lost exact size or escaped text", err)
	}
	yes := func(n desktopIncomingNotice) (bool, error) {
		if !strings.Contains(n.confirmation("approve"), pin) || !strings.Contains(n.confirmation("approve"), "overwrite") || !strings.Contains(n.confirmation("approve"), "9007199254740993") {
			t.Error("confirmation omitted exact review metadata")
		}
		return true, nil
	}
	if ok, err := a.decideDesktopIncoming(t.Context(), item.ID, "approve", func(desktopIncomingNotice) (bool, error) { return false, nil }); err != nil || ok || posts.Load() != 0 {
		t.Fatal("decline of dialog sent request")
	}
	if ok, err := a.decideDesktopIncoming(t.Context(), item.ID, "approve", func(desktopIncomingNotice) (bool, error) {
		mu.Lock()
		item.ReceivingDirectory = "/tmp/new"
		mu.Unlock()
		return true, nil
	}); err == nil || ok || posts.Load() != 0 {
		t.Fatal("stale review was applied")
	}
	if ok, err := a.decideDesktopIncoming(t.Context(), item.ID, "approve", yes); err != nil || !ok || posts.Load() != 1 {
		t.Fatal("verified decision failed", err)
	}
	mu.Lock()
	wrongReceipt = true
	mu.Unlock()
	if ok, err := a.decideDesktopIncoming(t.Context(), item.ID, "approve", yes); err == nil || ok || posts.Load() != 2 {
		t.Fatal("wrong receipt accepted")
	}
	mu.Lock()
	wrongReceipt = false
	wrongStatus = true
	mu.Unlock()
	if ok, err := a.decideDesktopIncoming(t.Context(), item.ID, "approve", yes); err == nil || ok || posts.Load() != 3 {
		t.Fatal("accepted wrong HTTP status even with valid receipt")
	}
	mu.Lock()
	malformed = true
	mu.Unlock()
	if _, err := a.IncomingRequests(); err == nil {
		t.Fatal("malformed list accepted")
	}
}

func TestDesktopIncomingRejectsMalformedRequiredFields(t *testing.T) {
	pin := strings.Repeat("a", 64)
	fixture := map[string]any{"id": pin, "peer": "lab", "fingerprint": pin, "transfer_key": pin + "-job-1", "name": "x", "kind": "file", "sha256": pin, "size": 0, "conflict_policy": "reject", "preserve_times": false, "preserve_permissions": false, "state": "pending", "expires": time.Now().Add(time.Minute).UTC()}
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode([]map[string]any{fixture})
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	if rows, err := a.IncomingRequests(); err != nil || len(rows) != 1 {
		t.Fatal("valid fixture rejected", err)
	}
	for _, field := range []string{"size", "preserve_times", "preserve_permissions"} {
		mu.Lock()
		value := fixture[field]
		delete(fixture, field)
		mu.Unlock()
		if _, err := a.IncomingRequests(); err == nil {
			t.Fatalf("accepted missing %s", field)
		}
		mu.Lock()
		fixture[field] = nil
		mu.Unlock()
		if _, err := a.IncomingRequests(); err == nil {
			t.Fatalf("accepted null %s", field)
		}
		mu.Lock()
		fixture[field] = value
		mu.Unlock()
	}
}
