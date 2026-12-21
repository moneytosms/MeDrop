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

func TestClipboardPolicyIsExplicitAndNeverDisplaysPin(t *testing.T) {
	var calls, pauses atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		if r.Method != http.MethodPost || r.URL.Path != "/v1/clipboard/auto" || r.Header.Get("Authorization") != "Bearer fixture" ||
			json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 1 {
			t.Error("unexpected policy request")
			http.Error(w, "private failure", 400)
			return
		}
		calls.Add(1)
		switch q["action"] {
		case "status":
		case "pause":
			pauses.Add(1)
		default:
			t.Error("unexpected mutation")
		}
		fmt.Fprintf(w, `{"auto_sync":true,"paused":%t,"peer":"phone\u001b[31m","target_eligible":true,"runtime":"not_implemented","runtime_reason":"source_provenance_unavailable","fingerprint":"private-pin"}`, pauses.Load() > 0)
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	m := screen{ctx: context.Background(), state: state, title: "Overview", width: 80}
	loading, load := m.Update(key('C'))
	if load == nil {
		t.Fatal("C did not open policy")
	}
	if _, cmd := loading.Update(key('p')); cmd != nil {
		t.Fatal("pause before status read")
	}
	reply := load()
	ready, _ := loading.Update(reply)
	view := ready.View()
	if calls.Load() != 1 || pauses.Load() != 0 || !strings.Contains(view, "Native watcher unavailable.") ||
		strings.Contains(view, "private-pin") || strings.Contains(view, "\x1b") || !strings.Contains(view, `phone\x1b`) {
		t.Fatalf("unexpected policy state: %q", view)
	}
	for _, forbidden := range []rune{'u', 'y'} {
		if _, cmd := ready.Update(key(forbidden)); cmd != nil {
			t.Fatal("unsupported policy mutation")
		}
	}
	width, _ := ready.Update(tea.WindowSizeMsg{Width: 10, Height: 8})
	for _, line := range strings.Split(width.View(), "\n") {
		if len(line) > 10 {
			t.Fatalf("layout overflow: %q", line)
		}
	}
	wait, act := ready.Update(key('p'))
	if act == nil {
		t.Fatal("pause not offered")
	}
	if _, again := wait.Update(key('p')); again != nil {
		t.Fatal("duplicate pause while waiting")
	}
	done, _ := wait.Update(act())
	if pauses.Load() != 1 || !strings.Contains(done.View(), "Policy: paused") {
		t.Fatal(done.View())
	}
	if _, cmd := done.Update(key('p')); cmd != nil {
		t.Fatal("offered a second pause")
	}
	back, _ := done.Update(tea.KeyMsg{Type: tea.KeyEsc})
	stale, _ := back.Update(reply)
	if stale.(screen).mode != "" || stale.(screen).title != "Overview" {
		t.Fatal("stale reply reopened policy")
	}
}

func TestClipboardPolicyWithoutDaemonIsInert(t *testing.T) {
	m := screen{ctx: context.Background(), state: t.TempDir()}
	open, load := m.loadClipboardPolicy(false)
	ready, _ := open.Update(load())
	if !strings.Contains(ready.View(), "Clipboard policy unavailable.") {
		t.Fatal(ready.View())
	}
	if _, cmd := ready.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}}); cmd != nil {
		t.Fatal("failed read allowed pause")
	}
}
