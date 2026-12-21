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

	tea "github.com/charmbracelet/bubbletea"
)

func TestTerminalCreatesOnlyPinnedPausedWatchAfterReview(t *testing.T) {
	folder := t.TempDir()
	pin := strings.Repeat("b", 64)
	var calls atomic.Int32
	var unsafe atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing local auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			_ = json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "paired", Pin: pin}})
		case "POST /v1/sync/watches":
			calls.Add(1)
			var q map[string]any
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 7 ||
				q["action"] != "add" || q["peer"] != "paired" || q["expected_peer_fingerprint"] != pin ||
				q["source"] != folder || q["grant"] != "docs" || q["start_paused"] != true ||
				q["interval_seconds"] != float64(300) {
				t.Error("unexpected watch creation contract")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "new", "peer": "paired", "fingerprint": pin, "source": folder,
				"grant": "docs", "interval_seconds": 300, "paused": !unsafe.Load()})
		default:
			t.Error("unexpected direct sync, resume, or unapproved route")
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
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	root := screen{ctx: context.Background(), state: state, title: syncReviewTitle, width: 90, height: 25}
	begin, load := root.Update(key("W"))
	if load == nil {
		t.Fatal("paused watch picker did not open")
	}
	peers, _ := begin.Update(load())
	grant, _ := peers.Update(enter)
	grant, _ = grant.Update(key("docs"))
	source, _ := grant.Update(enter)
	source, _ = source.Update(key(folder))
	review, action := source.Update(enter)
	if action != nil || !strings.Contains(review.View(), pin) || !strings.Contains(review.View(), "Saved paused") {
		t.Fatal("incomplete review or pre-confirmation write")
	}
	narrow, _ := review.Update(tea.WindowSizeMsg{Width: 24, Height: 10})
	if _, action := narrow.Update(key("y")); action != nil {
		t.Fatal("truncated review allowed creation")
	}
	if _, action := review.Update(enter); action != nil || calls.Load() != 0 {
		t.Fatal("Enter created a watch")
	}
	busy, apply := review.Update(key("y"))
	if apply == nil {
		t.Fatal("explicit confirmation failed")
	}
	if _, action := busy.Update(key("y")); action != nil {
		t.Fatal("repeated request while busy")
	}
	out, _ := busy.Update(apply())
	if calls.Load() != 1 || !strings.Contains(out.View(), "Paused watch saved.") {
		t.Fatal(out.View())
	}
	unsafe.Store(true)
	busy, apply = review.Update(key("y"))
	out, _ = busy.Update(apply())
	if !strings.Contains(out.View(), "Could not confirm creation") || calls.Load() != 2 {
		t.Fatal("invalid active response accepted")
	}
}
