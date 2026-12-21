package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestClearDesktopClipboardHistoryRequiresConfirmationAndReceipt(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodDelete || req.URL.RequestURI() != "/v1/clipboard/history" ||
			req.Header.Get("Authorization") != "Bearer desktop-fixture-token" || req.ContentLength != 0 {
			t.Error("unexpected saved history clear request")
		}
		switch calls.Add(1) {
		case 1:
			_, _ = w.Write([]byte(`{"deleted":2}`))
		case 2:
			_, _ = w.Write([]byte(`{"deleted":0}`))
		case 3:
			_, _ = w.Write([]byte(`{"deleted":-1}`))
		case 4:
			_, _ = w.Write([]byte(`{"unrelated":true}`))
		default:
			http.Error(w, "private daemon detail", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	app := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	if denied, err := app.clearClipboardHistory(t.Context(), func() (bool, error) { return false, nil }); err != nil || denied.Cleared || calls.Load() != 0 {
		t.Fatal("declining confirmation issued a DELETE")
	}
	yes := func() (bool, error) { return true, nil }
	for _, want := range []int{2, 0} {
		if got, err := app.clearClipboardHistory(t.Context(), yes); err != nil || !got.Cleared || got.Deleted != want {
			t.Fatalf("did not verify clear receipt: %+v %v", got, err)
		}
	}
	for range 3 {
		if got, err := app.clearClipboardHistory(t.Context(), yes); err == nil || got.Cleared ||
			strings.Contains(err.Error(), "private daemon detail") {
			t.Fatal("invalid receipt or daemon error was exposed as a success")
		}
	}
	if calls.Load() != 5 {
		t.Fatal("expected a single DELETE per confirmation")
	}
}

func TestDesktopClipboardHistoryReturnsOnlyBoundedExcerpts(t *testing.T) {
	preview := "<b>inert</b>\u202E\x1b" + strings.Repeat("é", 170)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/v1/clipboard/history" ||
			req.Header.Get("Authorization") == "" || req.ContentLength != 0 {
			t.Error("unexpected clipboard history request")
		}
		calls++
		p := map[string]any{"peer": "lab\x1b", "received": "2026-12-21T00:00:00Z", "size": 800,
			"format": "html", "preview": preview, "digest": "private digest", "payload": "private payload"}
		image := map[string]any{"peer": "lab", "received": "2026-12-21T00:00:00Z", "size": 800,
			"format": "png", "preview": "unexpected image text"}
		switch calls {
		case 1:
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": false, "entries": []any{p}})
		case 2:
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "entries": []any{p, image}})
		default:
			http.Error(w, "private daemon detail", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	app := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	off, err := app.ClipboardHistory()
	if err != nil || off.Enabled || len(off.Entries) != 0 {
		t.Fatalf("disabled lookup returned rows: %#v, %v", off, err)
	}
	on, err := app.ClipboardHistory()
	if err != nil || !on.Enabled || len(on.Entries) != 2 {
		t.Fatalf("enabled lookup: %#v, %v", on, err)
	}
	content, _ := json.Marshal(on)
	if n := len([]rune(on.Entries[0].Preview)); n != 160 || !strings.HasPrefix(on.Entries[0].Preview, "<b>inert</b>  ") ||
		on.Entries[0].Peer != "lab " || on.Entries[1].Preview != "" || strings.Contains(string(content), "private") {
		t.Fatal("history returned forbidden data or did not bound it")
	}
	if _, err := app.ClipboardHistory(); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("raw daemon error leaked")
	}
}

func TestRemoveDesktopClipboardHistoryEntryUsesOnlySelectedOpaqueKey(t *testing.T) {
	const firstID = "AAAAAAAAAAAAAAAA"
	const secondID = "BBBBBBBBBBBBBBBB"
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer desktop-fixture-token" || req.ContentLength != 0 {
			t.Error("unexpected history request authentication or body")
		}
		if req.Method == http.MethodGet && req.URL.RequestURI() == "/v1/clipboard/history" {
			_, _ = w.Write([]byte(`{"enabled":true,"entries":[
			  {"id":"` + firstID + `","peer":"left","received":"2026-12-21T00:00:00Z","size":8,"format":"text"},
			  {"id":"` + secondID + `","peer":"right","received":"2026-12-21T00:00:01Z","size":8,"format":"png"},
			  {"id":"../private","removal_key":"untrusted","peer":"invalid","received":"2026-12-21T00:00:02Z","size":8,"format":"text"}
			]}`))
			return
		}
		if req.Method != http.MethodDelete || req.URL.RequestURI() != "/v1/clipboard/history/"+secondID {
			t.Error("bridge targeted another record or clear-all")
		}
		switch attempts.Add(1) {
		case 1:
			_, _ = w.Write([]byte(`{"deleted":1}`))
		case 2:
			_, _ = w.Write([]byte(`{"deleted":2}`))
		default:
			http.Error(w, "private daemon detail", http.StatusNotFound)
		}
	}))
	defer server.Close()
	app := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	load := func() DesktopClipboardHistory {
		t.Helper()
		view, err := app.ClipboardHistory()
		if err != nil || len(view.Entries) != 3 || view.Entries[0].RemovalKey == "" || view.Entries[1].RemovalKey == "" || view.Entries[2].RemovalKey != "" {
			t.Fatalf("unexpected history view: %+v, %v", view, err)
		}
		encoded, _ := json.Marshal(view)
		if strings.Contains(string(encoded), firstID) || strings.Contains(string(encoded), secondID) || strings.Contains(string(encoded), "private") {
			t.Fatal("daemon IDs were exposed to the WebView")
		}
		return view
	}
	stale := load().Entries[1].RemovalKey
	key := load().Entries[1].RemovalKey
	if key == stale {
		t.Fatal("reload reused the old view key")
	}
	neverPrompt := func() (bool, error) { t.Fatal("invalid key opened a native prompt"); return false, nil }
	for _, invalid := range []string{"", stale, secondID, "../clipboard/history", "untrusted"} {
		if result, err := app.removeClipboardHistoryEntry(t.Context(), invalid, neverPrompt); err == nil || result.Removed {
			t.Fatal("invalid or old view key accepted")
		}
	}
	if result, err := app.removeClipboardHistoryEntry(t.Context(), key, func() (bool, error) { return false, nil }); err != nil || result.Removed || attempts.Load() != 0 {
		t.Fatal("cancel requested deletion")
	}
	yes := func() (bool, error) { return true, nil }
	if result, err := app.removeClipboardHistoryEntry(t.Context(), key, yes); err != nil || !result.Removed || attempts.Load() != 1 {
		t.Fatal("confirmed selected entry was not removed exactly once")
	}
	if result, err := app.removeClipboardHistoryEntry(t.Context(), key, neverPrompt); err == nil || result.Removed || attempts.Load() != 1 {
		t.Fatal("already used view key retried deletion")
	}
	for range 2 {
		key = load().Entries[1].RemovalKey
		if result, err := app.removeClipboardHistoryEntry(t.Context(), key, yes); err == nil || result.Removed || strings.Contains(err.Error(), "private daemon detail") {
			t.Fatal("invalid response was confirmed or leaked")
		}
	}
}
