package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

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
