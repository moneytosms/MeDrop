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

func TestTerminalCreateReceiptRequiresPinnedReadOnlyConfirmation(t *testing.T) {
	peer := "test\x1bname"
	pin := strings.Repeat("a", 64)
	receipt := strings.Repeat("b", 32)
	var lookups atomic.Int32
	var result atomic.Value
	result.Store(`{"state":"confirmed_created"}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing control authorization")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			// A record from the local daemon still needs safe text rendering.
			_ = json.NewEncoder(w).Encode([]syncDraftPeer{{Name: peer, Pin: pin}, {Name: "paired-recipient", Pin: pin}})
		case "POST /v1/sync/create-result":
			var fields map[string]string
			if err := json.NewDecoder(r.Body).Decode(&fields); err != nil || len(fields) != 3 ||
				fields["peer"] != "paired-recipient" || fields["target_fingerprint"] != pin || fields["result_id"] != receipt {
				t.Error("looked up a different receipt or used write input")
			}
			lookups.Add(1)
			_, _ = w.Write([]byte(result.Load().(string)))
		case "GET /v1/sync/grants", "GET /v1/sync/watches":
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Error("unexpected route in receipt workflow")
		}
	}))
	defer server.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "test-token"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	runes := func(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }
	start := screen{ctx: context.Background(), state: state, title: syncReviewTitle, width: 93, height: 20}
	prepare := func() tea.Model {
		t.Helper()
		open, command := start.Update(runes("r"))
		if command == nil {
			t.Fatal("receipt route missing")
		}
		menu, _ := open.Update(command())
		if !strings.Contains(menu.View(), `\x1b`) || strings.Contains(menu.View(), "\x1b") {
			t.Fatal("unexpected device-name rendering")
		}
		menu, _ = menu.Update(tea.KeyMsg{Type: tea.KeyDown})
		editor, _ := menu.Update(tea.KeyMsg{Type: tea.KeyEnter})
		editor, _ = editor.Update(runes("not-an-id"))
		editor, _ = editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if !strings.Contains(editor.View(), "32-digit") {
			t.Fatal("invalid result ID advanced")
		}
		id := runes(receipt)
		id.Paste = true
		editor, _ = editor.Update(id)
		review, cmd := editor.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if cmd != nil || !strings.Contains(review.View(), pin) || !strings.Contains(review.View(), receipt) {
			t.Fatal("the full selected recipient and result were not reviewed")
		}
		return review
	}
	review := prepare()
	narrow, _ := review.Update(tea.WindowSizeMsg{Width: 20, Height: 6})
	if _, cmd := narrow.Update(runes("y")); cmd != nil {
		t.Fatal("truncated review authorized lookup")
	}
	paste := runes("y")
	paste.Paste = true
	if _, cmd := review.Update(paste); cmd != nil {
		t.Fatal("pasted confirmation authorized lookup")
	}
	if _, cmd := review.Update(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || lookups.Load() != 0 {
		t.Fatal("lookup ran without explicit confirmation")
	}
	working, lookup := review.Update(runes("y"))
	if lookup == nil {
		t.Fatal("verified lookup did not start")
	}
	if _, duplicate := working.Update(runes("y")); duplicate != nil {
		t.Fatal("second confirmation resent lookup")
	}
	completed, _ := working.Update(lookup())
	if lookups.Load() != 1 || !strings.Contains(completed.View(), "previously confirmed creation") ||
		!strings.Contains(completed.View(), "does not check whether") {
		t.Fatal(completed.View())
	}
	result.Store(`{"state":"unknown","state":"confirmed_created"}`)
	working, lookup = prepare().Update(runes("y"))
	response := lookup()
	unknown, _ := working.Update(response)
	if !strings.Contains(unknown.View(), "Result unknown") || !strings.Contains(unknown.View(), "does not mean the file is absent") {
		t.Fatal(unknown.View())
	}
	canceled, _ := working.Update(tea.KeyMsg{Type: tea.KeyEsc})
	after, _ := canceled.Update(response)
	if strings.Contains(after.View(), "Result unknown") {
		t.Fatal("late receipt reply updated an abandoned screen")
	}
}
