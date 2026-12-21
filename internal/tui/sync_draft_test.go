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

func TestSyncDraftMakesOnlyOnePinnedPreview(t *testing.T) {
	var requests atomic.Int32
	pin := strings.Repeat("a", 64)
	folder := t.TempDir()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.URL.Path {
		case "/v1/peers":
			fmt.Fprintf(w, `[{"name":"paired","fingerprint":"%s"}]`, pin)
		case "/v1/sync":
			var q map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 5 ||
				q["target_fingerprint"] != pin || q["peer"] != "paired" || q["source"] != folder || q["grant"] != "docs" || q["dry_run"] != true {
				t.Error("unexpected preview payload")
			}
			requests.Add(1)
			fmt.Fprint(w, `{"files":[{"status":"create","bytes":19,"path":"private-rel"},{"status":"update","bytes":23},{"status":"unchanged","bytes":0}],"bytes":42}`)
		default:
			t.Error("unexpected route")
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(x string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(x)} }
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	m := screen{ctx: context.Background(), state: state, title: syncReviewTitle, width: 90}
	open, load := m.Update(key("d"))
	if load == nil {
		t.Fatal("d did not open sync dry run")
	}
	loaded, _ := open.Update(load())
	grant, _ := loaded.Update(enter)
	invalid, _ := grant.Update(key("not a grant"))
	same, c := invalid.Update(enter)
	if c != nil || same.(screen).syncDraft.phase != "grant" {
		t.Fatal("invalid grant accepted")
	}
	grant, _ = grant.Update(key("docs"))
	source, _ := grant.Update(enter)
	source, _ = source.Update(key(folder))
	confirm, act := source.Update(enter)
	if act != nil || requests.Load() != 0 || !strings.Contains(confirm.View(), "No files will be uploaded or deleted.") {
		t.Fatal("unexpected preview before confirmation")
	}
	if _, act := confirm.Update(enter); act != nil {
		t.Fatal("enter confirmed operation")
	}
	busy, act := confirm.Update(key("y"))
	if act == nil {
		t.Fatal("explicit confirmation failed")
	}
	if _, again := busy.Update(key("y")); again != nil {
		t.Fatal("repeated POST")
	}
	answer := act()
	done, _ := busy.Update(answer)
	if requests.Load() != 1 || !strings.Contains(done.View(), "Create 1, update 1, unchanged 1.") || !strings.Contains(done.View(), "create | 19 bytes | \"private-rel\"") {
		t.Fatal(done.View())
	}
	back, _ := done.Update(tea.KeyMsg{Type: tea.KeyEsc})
	stale, _ := back.Update(answer)
	if stale.(screen).mode == syncDraftMode {
		t.Fatal("late response reopened preview")
	}
}
