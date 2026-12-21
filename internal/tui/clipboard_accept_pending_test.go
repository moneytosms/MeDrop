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

	"deviceshare/internal/client"
	"deviceshare/internal/clipboard"
	tea "github.com/charmbracelet/bubbletea"
)

func TestTerminalClipboardAcceptPendingReviewAndLiteralPreview(t *testing.T) {
	state := t.TempDir()
	pin, generation := strings.Repeat("a", 64), strings.Repeat("b", 64)
	payload := "<b>literal</b>\x1b[2J" + strings.Repeat("x", 300)
	meta, err := clipboard.Describe("html", payload)
	if err != nil {
		t.Fatal(err)
	}
	var accepts atomic.Int32
	var bad atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture" ||
			json.NewDecoder(r.Body).Decode(&q) != nil || q["peer"] != "sender" || q["target_fingerprint"] != pin {
			t.Error("request did not bind the selected peer pin")
		}
		switch r.URL.Path {
		case "/v1/clipboard/pending":
			json.NewEncoder(w).Encode(map[string]string{"state": "pending", "generation": generation})
		case "/v1/clipboard/accept-pending":
			accepts.Add(1)
			if q["generation"] != generation {
				t.Error("accept changed generation")
			}
			if bad.Load() {
				w.Write([]byte(`{"state":"unknown"}`))
				return
			}
			json.NewEncoder(w).Encode(struct {
				State string `json:"state"`
				Text  string `json:"text"`
				clipboard.Metadata
			}{"accepted", payload, meta})
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model
	reset := func() {
		handle := client.CheckClipboardPendingPinned(t.Context(), state, "sender", pin)
		if handle == nil {
			t.Fatal("missing pending handle")
		}
		m = screen{mode: clipboardPendingMode, ctx: t.Context(), state: state, width: 42, height: 20, clipboardPending: clipboardPendingState{
			ctx: t.Context(), phase: "review", offer: handle, peers: []syncDraftPeer{{Name: "sender", Pin: pin}}}}
	}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	key := func(v string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(v), Paste: paste}
	}
	reset()
	if step(key("a", true)) != nil || m.(screen).clipboardPending.phase != "review" {
		t.Fatal("pasted a opened approval")
	}
	if step(key("a", false)) != nil || !strings.Contains(m.View(), "No OS clipboard") || accepts.Load() != 0 {
		t.Fatal("opening approval contacted peer")
	}
	step(key("n", false))
	if m.(screen).clipboardPending.phase != "review" {
		t.Fatal("cancel did not return to pending review")
	}
	step(key("a", false))
	step(tea.WindowSizeMsg{Width: 35, Height: 8})
	if step(key("y", false)) != nil {
		t.Fatal("tiny review accepted")
	}
	step(tea.WindowSizeMsg{Width: 42, Height: 20})
	if step(key("y", true)) != nil {
		t.Fatal("pasted y accepted")
	}
	goAccept := step(key("y", false))
	if goAccept == nil || step(key("y", false)) != nil {
		t.Fatal("accept must be one attempt")
	}
	step(goAccept())
	if accepts.Load() != 1 || strings.Contains(m.View(), "<b>") || !strings.Contains(m.View(), "p Reveal") {
		t.Fatal(m.View())
	}
	step(key("p", true))
	if strings.Contains(m.View(), "<b>") {
		t.Fatal("pasted reveal disclosed payload")
	}
	step(key("p", false))
	if view := m.View(); !strings.Contains(view, "<b>literal</b>") || !strings.Contains(view, `\x1b`) || strings.Contains(view, "\x1b") ||
		strings.Contains(view, strings.Repeat("x", 160)) || strings.Contains(view, generation) {
		t.Fatal("preview not safely constrained")
	}
	reset()
	step(key("a", false))
	late := step(key("y", false))()
	step(tea.KeyMsg{Type: tea.KeyEsc})
	step(late)
	if m.(screen).mode == clipboardPendingMode || strings.Contains(m.View(), "<b>") {
		t.Fatal("stale result reactivated the closed preview")
	}
	reset()
	bad.Store(true)
	step(key("a", false))
	step(step(key("y", false))())
	if !strings.Contains(m.View(), "Acceptance was not confirmed") || strings.Contains(m.View(), "p Reveal") {
		t.Fatal(m.View())
	}
}
