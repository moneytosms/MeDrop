package tui

import (
	"encoding/json"
	tea "github.com/charmbracelet/bubbletea"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestQueueExpiryReviewedExactTransferAndReceipt(t *testing.T) {
	state := t.TempDir()
	var calls atomic.Int32
	var scenario atomic.Value
	scenario.Store("2h")
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var q map[string]string
		if r.Method != "POST" || r.URL.Path != "/v1/queue" || r.Header.Get("Authorization") != "Bearer fixture" || json.NewDecoder(r.Body).Decode(&q) != nil || q["id"] != "selected" || q["action"] != "expire" || q["after"] != scenario.Load().(string) {
			t.Errorf("wrong expiry request: %v", q)
		}
		out := map[string]any{"id": "selected", "status": "queued"}
		switch q["after"] {
		case "2h":
			out["expires"] = time.Now().UTC().Add(2 * time.Hour)
		case "1h":
			out["id"] = "wrong"
			out["expires"] = time.Now().UTC().Add(time.Hour)
		}
		json.NewEncoder(w).Encode(out)
	}))
	defer h.Close()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	initial := func() screen {
		return screen{ctx: t.Context(), state: state, mode: "queue actions", width: 80, height: 24, choices: []choice{{Label: "terminal", Value: "done", QueueStatus: "complete"}, {Label: "queued · peer", Value: "selected", QueueStatus: "queued"}}, page: 1}
	}
	var m tea.Model = initial()
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	if step(key("e", true)) != nil || m.(screen).mode != "queue actions" {
		t.Fatal("pasted action started expiry")
	}
	step(key("e", false))
	step(key("0s", true))
	step(enter)
	if m.(screen).pendingQueue.phase != "input" {
		t.Fatal("invalid duration accepted")
	}
	step(tea.KeyMsg{Type: tea.KeyCtrlU})
	step(key("2h", true))
	step(enter)
	if !strings.Contains(m.View(), "selected") || !strings.Contains(m.View(), "2h") {
		t.Fatal(m.View())
	}
	if step(key("y", true)) != nil {
		t.Fatal("paste confirmed")
	}
	step(tea.WindowSizeMsg{Width: 20, Height: 6})
	if step(key("y", false)) != nil {
		t.Fatal("blind approval")
	}
	step(tea.WindowSizeMsg{Width: 80, Height: 24})
	cmd := step(key("y", false))
	if cmd == nil || step(key("y", false)) != nil || calls.Load() != 0 {
		t.Fatal("not single reviewed update")
	}
	step(cmd())
	if calls.Load() != 1 || !strings.Contains(m.View(), "expiry confirmed") {
		t.Fatal(m.View())
	}
	for _, v := range []string{"never", "1h"} {
		scenario.Store(v)
		m = initial()
		step(key("e", false))
		step(key(v, true))
		step(enter)
		cmd = step(key("y", false))
		if cmd == nil {
			t.Fatal("missing expiry")
		}
		step(cmd())
		if v == "never" && !strings.Contains(m.View(), "expiry removed") || v == "1h" && !strings.Contains(m.View(), "not confirmed") {
			t.Fatal(m.View())
		}
	}
	if calls.Load() != 3 {
		t.Fatal("unexpected expiry requests")
	}
	m = initial()
	step(key("k", false))
	step(key("e", false))
	if m.(screen).mode != "queue actions" {
		t.Fatal("expiry offered for terminal job")
	}
}
func TestQueueCancelDiscardBlockPasteAndTinyReview(t *testing.T) {
	for _, action := range []string{"cancel", "discard"} {
		v := screen{width: 80, height: 24}.confirmQueue(action, choice{Label: "peer", Value: "job"})
		for _, k := range []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune{'y'}, Paste: true}, {Type: tea.KeyRunes, Runes: []rune{'y'}, Alt: true}} {
			if _, cmd := v.Update(k); cmd != nil {
				t.Fatal("nonliteral approval")
			}
		}
		v.width, v.height = 12, 5
		if _, cmd := v.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}); cmd != nil {
			t.Fatal("blind destructive action")
		}
	}
}
