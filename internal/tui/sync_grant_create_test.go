package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestCreateReceivingGrantRequiresFullPinnedReview(t *testing.T) {
	pin := strings.Repeat("a", 64)
	root := t.TempDir()
	peer := "work\x1b[31m"
	var posts atomic.Int32
	var refuse atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing local authorization")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			_ = json.NewEncoder(w).Encode([]syncDraftPeer{{Name: peer, Pin: pin}})
		case "POST /v1/sync/grants":
			posts.Add(1)
			var q map[string]any
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 5 ||
				q["root"] != root || q["peer"] != peer || q["name"] != "docs" ||
				q["expected_peer_fingerprint"] != pin || q["require_new"] != true {
				t.Error("create does not guard the exact selected local grant and peer")
			}
			if refuse.Load() {
				http.Error(w, "fixture internal details", http.StatusConflict)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "docs", "root": root, "peer": peer, "fingerprint": pin, "revision": "fixture",
			})
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()
	state := t.TempDir()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	initial := screen{ctx: context.Background(), state: state, title: syncReviewTitle, width: 90, height: 24}
	start, get := initial.Update(key("a"))
	if get == nil {
		t.Fatal("grant key did not start")
	}
	picker, _ := start.Update(get())
	name, _ := picker.Update(enter)
	name, _ = name.Update(key("docs"))
	folder, _ := name.Update(enter)
	folder, _ = folder.Update(key(root))
	confirm, cmd := folder.Update(enter)
	if cmd != nil || !strings.Contains(confirm.View(), pin) || strings.Contains(confirm.View(), "\x1b[31m") {
		t.Fatal("review was truncated, unsafe, or submitted")
	}
	narrow, _ := confirm.Update(tea.WindowSizeMsg{Width: 23, Height: 9})
	if _, cmd := narrow.Update(key("y")); cmd != nil {
		t.Fatal("truncated review allowed creation")
	}
	if _, cmd := confirm.Update(enter); cmd != nil || posts.Load() != 0 {
		t.Fatal("non-confirming action submitted a grant")
	}
	working, submit := confirm.Update(key("y"))
	if submit == nil {
		t.Fatal("confirmation did not submit")
	}
	if _, again := working.Update(key("y")); again != nil {
		t.Fatal("repeated key queued a second action")
	}
	reply := submit()
	finished, _ := working.Update(reply)
	if posts.Load() != 1 || !strings.Contains(finished.View(), "Grant saved.") {
		t.Fatalf("unexpected result: %s", finished.View())
	}
	back, _ := finished.Update(tea.KeyMsg{Type: tea.KeyEsc})
	stale, _ := back.Update(reply)
	if stale.(screen).mode == syncGrantMode {
		t.Fatal("stale response reopened the grant")
	}

	refuse.Store(true)
	working, submit = confirm.Update(key("y"))
	rejected, _ := working.Update(submit())
	if view := rejected.View(); !strings.Contains(view, "Could not confirm creation") ||
		strings.Contains(view, "fixture internal details") || posts.Load() != 2 {
		t.Fatal(fmt.Sprintf("unexpected rejection view: %s", view))
	}
}
