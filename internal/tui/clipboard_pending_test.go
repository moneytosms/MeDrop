package tui

import (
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

func TestTerminalClipboardPendingPinsCheckAndDeclinesOnlyAfterReview(t *testing.T) {
	state := t.TempDir()
	pin, generation := strings.Repeat("a", 64), strings.Repeat("b", 64)
	peer := "selected\x1b[2J"
	var checks, declines atomic.Int32
	var badReply atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing local control token")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			json.NewEncoder(w).Encode([]syncDraftPeer{{Name: peer, Pin: pin}})
		case "POST /v1/clipboard/pending", "POST /v1/clipboard/decline-pending":
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["peer"] != peer || body["target_fingerprint"] != pin {
				t.Error("request did not use the exact reviewed pin")
			}
			if r.URL.Path == "/v1/clipboard/pending" {
				checks.Add(1)
				if len(body) != 2 {
					t.Error("unexpected check payload")
				}
				if badReply.Load() {
					w.Write([]byte(`{"state":"pending","text":"private"}`))
					return
				}
				json.NewEncoder(w).Encode(map[string]string{"state": "pending", "generation": generation})
				return
			}
			declines.Add(1)
			if len(body) != 3 || body["generation"] != generation {
				t.Error("decline did not bind exact generation")
			}
			w.Write([]byte(`{"state":"declined"}`))
		default:
			t.Errorf("unexpected route, possible pull fallback: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, width: 42, height: 20}
	step := func(msg tea.Msg) tea.Cmd {
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		return cmd
	}
	key := func(v string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(v), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	escape := tea.KeyMsg{Type: tea.KeyEsc}
	start := func() tea.Cmd {
		load := step(key("O", false))
		if load == nil {
			t.Fatal("missing pending offer mode")
		}
		step(load())
		if got := m.View(); strings.Contains(got, "\x1b") || !strings.Contains(got, `\x1b`) {
			t.Fatal("unsafe or missing reviewed peer label")
		}
		if step(enter) != nil || step(key("y", false)) != nil {
			t.Fatal("selection alone attempted a request")
		}
		check := step(enter)
		if check == nil {
			t.Fatal("explicit check unavailable")
		}
		return check
	}
	if step(key("O", true)) != nil {
		t.Fatal("pasted mode shortcut performed action")
	}
	check := start()
	waiting := check()
	step(escape)
	step(waiting)
	if m.(screen).mode == clipboardPendingMode || declines.Load() != 0 {
		t.Fatal("late response reactivated cancelled workflow")
	}
	check = start()
	step(check())
	if strings.Contains(m.View(), generation) || !strings.Contains(m.View(), "Pending offer confirmed") {
		t.Fatal(m.View())
	}
	if step(key("y", true)) != nil {
		t.Fatal("paste attempted decline")
	}
	step(tea.WindowSizeMsg{Width: 30, Height: 7})
	if step(key("y", false)) != nil {
		t.Fatal("tiny display attempted decline")
	}
	step(tea.WindowSizeMsg{Width: 42, Height: 20})
	decline := step(key("y", false))
	if decline == nil || step(key("y", false)) != nil {
		t.Fatal("expected exactly one decline")
	}
	step(decline())
	if checks.Load() != 2 || declines.Load() != 1 || !strings.Contains(m.View(), "Declined the checked") {
		t.Fatal(m.View())
	}
	step(escape)
	badReply.Store(true)
	check = start()
	step(check())
	if !strings.Contains(m.View(), clipboardPendingUnknown) || strings.Contains(m.View(), "private") || step(key("y", false)) != nil || declines.Load() != 1 {
		t.Fatal("malformed pending response could be used")
	}
}
