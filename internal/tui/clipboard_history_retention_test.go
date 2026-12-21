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

func TestHistoryRetentionRequiresCompleteLiteralReviewAndPatchesOnlyChangedField(t *testing.T) {
	var count, ttl, gets, posts atomic.Int32
	count.Store(20)
	ttl.Store(86400)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/config" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		switch r.Method {
		case http.MethodGet:
			gets.Add(1)
		case http.MethodPost:
			posts.Add(1)
			var patch map[string]map[string]int
			if json.NewDecoder(r.Body).Decode(&patch) != nil || len(patch) != 1 || len(patch["clipboard"]) != 1 || patch["clipboard"]["history_limit"] != 15 {
				t.Error("expected a count-only patch")
			}
			count.Store(15)
		default:
			t.Error("unexpected method")
		}
		fmt.Fprintf(w, `{"clipboard":{"history_limit":%d,"history_ttl_seconds":%d,"history_enabled":true,"auto_sync":true},"receiving":{"default_dir":"private-env"}}`, count.Load(), ttl.Load())
	}))
	defer server.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	start, load := (screen{ctx: context.Background(), state: state, title: clipboardHistoryTitle, width: 80, height: 16}).Update(key("e"))
	edit, _ := start.Update(load())
	same, _ := edit.Update(enter)
	if same.(screen).retention.phase != "edit" || gets.Load() != 1 || posts.Load() != 0 {
		t.Fatal("read-only/no-op path failed")
	}
	field, _ := edit.Update(key("c"))
	bad, _ := field.Update(key("0"))
	bad, _ = bad.Update(enter)
	if bad.(screen).retention.phase != "count" {
		t.Fatal("zero became a valid draft")
	}
	field, _ = field.Update(key("1"))
	field, _ = field.Update(key("5"))
	edit, _ = field.Update(enter)
	review, _ := edit.Update(enter)
	if !strings.Contains(review.View(), "20 → 15") || !strings.Contains(review.View(), "remove previously saved") || strings.Contains(review.View(), "private-env") {
		t.Fatal(review.View())
	}
	narrow, _ := review.Update(tea.WindowSizeMsg{Width: 44, Height: 5})
	if _, cmd := narrow.Update(key("y")); cmd != nil {
		t.Fatal("hidden review authorized save")
	}
	paste := key("y")
	paste.Paste = true
	for _, msg := range []tea.KeyMsg{paste, enter} {
		if _, cmd := review.Update(msg); cmd != nil {
			t.Fatal("non-literal confirmation authorized save")
		}
	}
	back, _ := review.Update(tea.KeyMsg{Type: tea.KeyEsc})
	stale, _ := back.Update(retentionReply{id: review.(screen).request, value: &historyRetention{1, 60}})
	if stale.(screen).mode == retentionMode || posts.Load() != 0 {
		t.Fatal("old response revived canceled edit")
	}
	count.Store(21)
	staleWork, staleSave := review.Update(key("y"))
	result, _ := staleWork.Update(staleSave())
	if posts.Load() != 0 || !strings.Contains(result.View(), "Reload to review") {
		t.Fatal("stale field was written")
	}
	count.Store(20)
	ttl.Store(43200)
	working, save := review.Update(key("y"))
	if save == nil {
		t.Fatal("no save requested")
	}
	if _, again := working.Update(key("y")); again != nil {
		t.Fatal("repeat requested save")
	}
	done, _ := working.Update(save())
	if posts.Load() != 1 || gets.Load() != 4 || ttl.Load() != 43200 || !strings.Contains(done.View(), "retention updated") {
		t.Fatal(done.View())
	}
}
