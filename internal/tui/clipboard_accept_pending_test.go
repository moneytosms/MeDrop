package tui

import (
	"context"
	"encoding/json"
	"errors"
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

	for _, tc := range []struct {
		name                                        string
		unavailable, stale, writerFail, closeBefore bool
		accept, write                               int32
		expected                                    string
	}{
		{"copy-success", false, false, false, false, 1, 1, "Clipboard writer accepted checked text."},
		{"copy-unavailable", true, false, false, false, 0, 0, "No offer was pulled."},
		{"copy-stale", false, true, false, false, 1, 0, "Acceptance was not confirmed."},
		{"copy-write-failure", false, false, true, false, 1, 1, "The checked offer was consumed."},
		{"copy-canceled-before-command", false, false, false, true, 0, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad.Store(tc.stale)
			reset()
			x := m.(screen)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			x.clipboardPending.ctx, x.clipboardPending.cancel = ctx, cancel
			before := accepts.Load()
			preflights := 0
			var writes int32
			x.clipboardWriterPreflight = func() (client.ClipboardTextWriter, error) {
				preflights++
				if accepts.Load() != before {
					t.Fatal("writer check after acceptance")
				}
				if tc.unavailable {
					return nil, errors.New(payload)
				}
				return func(c context.Context, text string) error {
					writes++
					if _, ok := c.Deadline(); !ok || text != payload || accepts.Load() != before+1 {
						t.Fatal("incorrect confirmed copy")
					}
					if tc.writerFail {
						return errors.New(payload)
					}
					return nil
				}, nil
			}
			m = x
			if step(key("c", true)) != nil || m.(screen).clipboardPending.phase != "review" {
				t.Fatal("pasted c opened approval")
			}
			if step(key("c", false)) != nil || m.(screen).clipboardPending.phase != "copy-review" || !strings.Contains(m.View(), "Replaces the local OS clipboard.") || preflights != 0 {
				t.Fatal("missing explicit copy review")
			}
			step(key("n", false))
			if m.(screen).clipboardPending.phase != "review" {
				t.Fatal("No did not return to review")
			}
			step(key("c", false))
			step(tea.WindowSizeMsg{Width: 35, Height: 8})
			if step(key("y", false)) != nil {
				t.Fatal("tiny copy approval accepted")
			}
			step(tea.WindowSizeMsg{Width: 42, Height: 20})
			rows, fits := m.(screen).clipboardPendingIdentity()
			if !fits || !strings.Contains(strings.Join(rows, ""), pin) {
				t.Fatal("incomplete reviewed pin")
			}
			if step(key("y", true)) != nil {
				t.Fatal("pasted y accepted")
			}
			cmd := step(key("y", false))
			if cmd == nil || step(key("y", false)) != nil || preflights != 0 || accepts.Load() != before {
				t.Fatal("expected exactly one deferred attempt")
			}
			if tc.closeBefore {
				step(tea.KeyMsg{Type: tea.KeyEsc})
			}
			step(cmd())
			if accepts.Load() != before+tc.accept || writes != tc.write {
				t.Fatal("copy had wrong effect or retried")
			}
			if tc.closeBefore {
				if preflights != 0 || m.(screen).mode == clipboardPendingMode {
					t.Fatal("canceled command reopened or accessed writer")
				}
			} else {
				if preflights != 1 || !strings.Contains(m.View(), tc.expected) || strings.Contains(m.View(), "<b>") || strings.Contains(m.View(), "p Reveal") || strings.Contains(m.View(), generation) {
					t.Fatalf("unexpected copy result: %q", m.View())
				}
			}
		})
	}
}
