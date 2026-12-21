package tui

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestClipboardHistoryViewOmitsClipboardContents(t *testing.T) {
	cases := []struct{ name, response, want string }{
		{"disabled", `{"enabled":false,"entries":[]}`, "history is disabled"},
		{"empty", `{"enabled":true,"entries":[]}`, "history is empty"},
		{"entries", `{"enabled":true,"entries":[{"format":"png","size":42,"received":"2026-12-20T08:00:00Z","peer":"private-peer","id":"private-id","preview":"private-content"},{"format":"\u001b[31m","size":9,"received":"2026-12-20T08:00:00Z"}]}`, "png  42 bytes"},
		{"invalid", `{"entries":[]}`, "history unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/v1/clipboard/history" || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("unexpected history request")
					http.Error(w, "unexpected request", 400)
					return
				}
				fmt.Fprint(w, tc.response)
			}))
			defer s.Close()
			state := t.TempDir()
			for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			m := screen{ctx: context.Background(), state: state}
			next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'H'}})
			if cmd == nil || next.(screen).title != clipboardHistoryTitle {
				t.Fatal("H did not open the history view")
			}
			result := cmd()
			next, _ = next.Update(result)
			body := next.(screen).body
			if !strings.Contains(body, tc.want) || strings.ContainsAny(body, "\x1b") || strings.Contains(body, "private-") {
				t.Fatalf("unexpected history: %q", body)
			}
			narrow, _ := next.Update(tea.WindowSizeMsg{Width: 12, Height: 8})
			for _, line := range strings.Split(narrow.View(), "\n") {
				if len(line) > 12 {
					t.Fatalf("row exceeds width: %q", line)
				}
			}
			back, action := next.Update(tea.KeyMsg{Type: tea.KeyEsc})
			if action != nil || back.(screen).title != "Overview" {
				t.Fatal("Esc must return without quitting")
			}
			back, _ = back.Update(result)
			if back.(screen).title != "Overview" {
				t.Fatal("stale history overwrote newer screen")
			}
			var out bytes.Buffer
			if err := Run(m.ctx, state, strings.NewReader("H\nx\n"), &out); err != nil || !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), "private-") {
				t.Fatalf("fallback: %s %v", &out, err)
			}
		})
	}
}
