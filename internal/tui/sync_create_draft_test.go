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

func TestOneCreateDraftUsesReviewedMetadataOnly(t *testing.T) {
	for _, narrow := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary terminal", true: "narrow terminal"}[narrow], func(t *testing.T) {
			var posts atomic.Int32
			var fail atomic.Bool
			source, state := t.TempDir(), t.TempDir()
			pin, other, revision := strings.Repeat("b", 64), strings.Repeat("a", 64), strings.Repeat("c", 64)
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("missing loopback authorization")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/peers":
					_ = json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "Other", Pin: other}, {Name: "Selected", Pin: pin}})
				case "POST /v1/sync/review-create":
					posts.Add(1)
					var req map[string]string
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req) != 5 ||
						req["peer"] != "Selected" || req["target_fingerprint"] != pin ||
						req["grant"] != "scoped" || req["source"] != source || req["relative_path"] != "proof.txt" {
						t.Errorf("unexpected reviewed request: %v (%v)", req, err)
					}
					if fail.Load() {
						http.Error(w, "private fixture path detail", 409)
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"peer": "Selected", "target_fingerprint": pin,
						"grant": "scoped", "grant_revision": revision, "relative_path": "proof.txt", "size_bytes": 13,
						"destination_state": "absent", "source_content_verified": false, "observed_at": "2026-12-21T12:00:00Z"})
				default:
					t.Errorf("unintended route %s %s", r.Method, r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer s.Close()
			for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			width, height := 110, 35
			if narrow {
				width, height = 12, 10
			}
			var m tea.Model = screen{ctx: t.Context(), state: state, title: syncReviewTitle, width: width, height: height}
			char := func(v rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{v}} }
			enter := tea.KeyMsg{Type: tea.KeyEnter}
			apply := func(k tea.KeyMsg) tea.Cmd { var c tea.Cmd; m, c = m.Update(k); return c }
			stage := func() {
				c := apply(char('D'))
				if c == nil {
					t.Fatal("review did not open")
				}
				m, _ = m.Update(c())
				_ = apply(char('j'))
				_ = apply(enter)
				// Grant editing shares the original non-paste sync draft input.
				for _, c := range "scoped" {
					_ = apply(char(c))
				}
				_ = apply(enter)
				_ = apply(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(source), Paste: true})
				_ = apply(enter)
				_ = apply(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("proof.txt"), Paste: true})
				if apply(enter) != nil || m.(screen).syncDraft.phase != "confirm" {
					t.Fatal("Enter should only stage review")
				}
			}
			stage()
			d := m.(screen)
			rows := strings.Join(d.oneCreateRows(), "")
			for _, expected := range []string{pin, "Selected", "scoped", "proof.txt", "No file will be sent"} {
				if !strings.Contains(rows, expected) {
					t.Fatalf("review omitted %q", expected)
				}
			}
			paste := char('y')
			paste.Paste = true
			if apply(paste) != nil || apply(enter) != nil || posts.Load() != 0 {
				t.Fatal("paste or Enter contacted daemon")
			}
			if narrow && apply(char('y')) != nil {
				t.Fatal("early confirmation did not wait for scroll")
			}
			if apply(char('n')) != nil || m.(screen).syncDraft.phase != "source" {
				t.Fatal("decline did not return to editing")
			}
			_ = apply(enter)
			_ = apply(enter)
			for range len(d.oneCreateRows()) {
				_ = apply(tea.KeyMsg{Type: tea.KeyPgDown})
			}
			for _, line := range strings.Split(m.View(), "\n") {
				if len(line) > width {
					t.Fatalf("terminal is too narrow for %q", line)
				}
			}
			c := apply(char('y'))
			if c == nil || apply(char('y')) != nil {
				t.Fatal("single deliberate check expected")
			}
			reply := c()
			m, _ = m.Update(reply)
			if msg := m.(screen).syncDraft.notice; posts.Load() != 1 ||
				!strings.Contains(msg, "No file sent. No destination reserved.") {
				t.Fatalf("unexpected completed review: %q", msg)
			}
			if apply(char('y')) != nil {
				t.Fatal("result offered a write or repeat")
			}
			_ = apply(tea.KeyMsg{Type: tea.KeyEsc})
			m, _ = m.Update(reply)
			if m.(screen).mode == syncDraftMode {
				t.Fatal("stale completion reopened closed review")
			}
			fail.Store(true)
			stage()
			for range len(d.oneCreateRows()) {
				_ = apply(tea.KeyMsg{Type: tea.KeyPgDown})
			}
			c = apply(char('y'))
			if c == nil {
				t.Fatal("fresh check did not run")
			}
			m, _ = m.Update(c())
			if msg := m.(screen).syncDraft.notice; posts.Load() != 2 ||
				!strings.Contains(msg, "No file was sent.") || strings.Contains(msg, "private") {
				t.Fatalf("failed review was not sanitized: %q", msg)
			}
		})
	}
}
