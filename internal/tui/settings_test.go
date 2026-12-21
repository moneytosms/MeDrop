package tui

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSettingsExplicitPartialSave(t *testing.T) {
	var posts atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/config" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected request %s", r.URL.Path)
			return
		}
		switch r.Method {
		case "GET":
			_, _ = io.WriteString(w, `{"receiving":{"conflict_policy":"reject","default_dir":"folder\u001b","preserve_times":false}}`)
		case "POST":
			var patch map[string]map[string]any
			if json.NewDecoder(r.Body).Decode(&patch) != nil || len(patch) != 1 || len(patch["receiving"]) != 1 || patch["receiving"]["conflict_policy"] != "rename" {
				t.Error("not a partial receiving patch")
			}
			if posts.Add(1) == 1 {
				http.Error(w, "reject fixture \x1b", 400)
				return
			}
			_, _ = io.WriteString(w, `{"receiving":{"conflict_policy":"rename","default_dir":"folder\u001b","preserve_times":false}}`)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := screen{ctx: t.Context(), state: state, title: "Overview"}
	runeKey := func(v rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{v}} }
	next, cmd := m.Update(runeKey('S'))
	if cmd == nil {
		t.Fatal("settings shortcut did not read")
	}
	next, _ = next.Update(cmd())
	if strings.Contains(next.View(), "\x1b") {
		t.Fatal("unsafe config display")
	}
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil || posts.Load() != 0 {
		t.Fatal("editing saved without an explicit action")
	}
	next, cmd = next.Update(runeKey('s'))
	if cmd == nil {
		t.Fatal("no explicit save command")
	}
	next, _ = next.Update(cmd())
	editor := next.(screen).settings
	if editor.current.ConflictPolicy != "reject" || editor.draft.ConflictPolicy != "rename" || strings.Contains(next.View(), "\x1b") {
		t.Fatal("save failure lost draft or printed control")
	}
	next, cmd = next.Update(runeKey('s'))
	next, _ = next.Update(cmd())
	editor = next.(screen).settings
	if editor.current != editor.draft || posts.Load() != 2 {
		t.Fatal("retry not confirmed")
	}
}
func TestSettingsOfflineAndStaleReply(t *testing.T) {
	m := screen{ctx: t.Context(), state: t.TempDir(), width: 18, height: 8}
	pending, cmd := m.openSettings()
	result := cmd()
	next, _ := pending.Update(result)
	if next.(screen).settings.loaded || !strings.Contains(next.View(), "r Retry") {
		t.Fatal("offline state missing")
	}
	for _, line := range strings.Split(next.View(), "\n") {
		if len(line) > 18 {
			t.Fatal("narrow view overflow")
		}
	}
	next, _ = pending.Update(tea.KeyMsg{Type: tea.KeyEsc})
	next, _ = next.Update(result)
	if next.(screen).mode == settingsMode {
		t.Fatal("stale reply reopened settings")
	}
	if validDirDraft("relative") {
		t.Fatal("relative directory accepted")
	}
}
