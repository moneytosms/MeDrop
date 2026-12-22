package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"deviceshare/internal/clipboard"
	tea "github.com/charmbracelet/bubbletea"
)

func TestTerminalClipboardPullPinsConsentAndExplicitReveal(t *testing.T) {
	pin := strings.Repeat("a", 64)
	const offered = "<b>sample</b>\x1b[31m\nprivate clipboard excerpt"
	meta, err := clipboard.Describe("html", offered)
	if err != nil {
		t.Fatal(err)
	}
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			_ = json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "paired", Pin: pin}})
		case "POST /v1/clipboard/pull":
			posts.Add(1)
			var req map[string]string
			if json.NewDecoder(r.Body).Decode(&req) != nil || len(req) != 2 || req["peer"] != "paired" || req["target_fingerprint"] != pin {
				t.Error("pull lost the selected pin or requested extra capabilities")
			}
			_ = json.NewEncoder(w).Encode(struct {
				clipboard.Metadata
				Text string `json:"text"`
			}{meta, offered})
		default:
			t.Error("unexpected peer route")
		}
	}))
	defer server.Close()
	state := t.TempDir()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(x string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(x)} }
	initial := screen{ctx: context.Background(), state: state, title: "Overview", width: 80, height: 25}
	start, load := initial.Update(key("L"))
	if load == nil {
		t.Fatal("could not open clipboard pull")
	}
	list, _ := start.Update(load())
	review, _ := list.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(review.View(), "consumes") || posts.Load() != 0 {
		t.Fatal("review was not read-only")
	}
	if _, cmd := review.Update(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil {
		t.Fatal("Enter pulled an offer")
	}
	if _, cmd := review.Update(key("n")); cmd != nil {
		t.Fatal("decline pulled an offer")
	}
	narrow, _ := review.Update(tea.WindowSizeMsg{Width: 30, Height: 7})
	if _, cmd := narrow.Update(key("y")); cmd != nil {
		t.Fatal("truncated review allowed pull")
	}
	wait, cmd := review.Update(key("y"))
	if cmd == nil {
		t.Fatal("explicit pull did not start")
	}
	if _, again := wait.Update(key("y")); again != nil {
		t.Fatal("duplicate pull")
	}
	result := cmd()
	got, _ := wait.Update(result)
	if posts.Load() != 1 || strings.Contains(got.View(), "sample") || !strings.Contains(got.View(), "Received html") {
		t.Fatalf("default result exposed content: %s", got.View())
	}
	revealed, _ := got.Update(key("p"))
	view := revealed.View()
	if !strings.Contains(view, "<b>sample</b>") || strings.Contains(view, "\x1b") || !strings.Contains(view, `\x1b`) {
		t.Fatalf("preview was not escaped: %q", view)
	}
	closed, _ := revealed.Update(tea.KeyMsg{Type: tea.KeyEsc})
	stale, _ := closed.Update(result)
	if strings.Contains(stale.View(), "sample") || stale.(screen).clipboardPull.excerpt != "" {
		t.Fatal("closed preview retained/repopulated")
	}
}

func TestTerminalClipboardPullRejectsPastedOrAltShortcut(t *testing.T) {
	initial := screen{ctx: context.Background(), title: "Overview", width: 80, height: 25}
	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("L"), Paste: true},
		{Type: tea.KeyRunes, Runes: []rune("L"), Alt: true},
	} {
		next, cmd := initial.Update(key)
		if cmd != nil || next.(screen).mode == clipboardPullMode {
			t.Fatal("non-explicit shortcut opened clipboard receive")
		}
	}
	next, cmd := initial.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("L")})
	if cmd == nil || next.(screen).mode != clipboardPullMode {
		t.Fatal("explicit shortcut did not open clipboard receive")
	}
}
