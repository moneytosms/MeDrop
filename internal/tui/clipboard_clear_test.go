package tui

import (
	"context"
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

func TestClearHistoryRequiresExplicitConfirmation(t *testing.T) {
	for _, c := range []struct {
		name           string
		code           int
		response, want string
	}{
		{"success", 200, `{"deleted":2}`, "Deleted entries: 2."},
		{"invalid", 200, `{"deleted":null}`, "Could not confirm deletion."},
		{"daemon error", 500, "private error\x1b", "Could not confirm deletion."},
	} {
		t.Run(c.name, func(t *testing.T) {
			var gets, deletes atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/clipboard/history" || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("unexpected request")
				}
				switch r.Method {
				case http.MethodGet:
					gets.Add(1)
					if deletes.Load() == 0 {
						fmt.Fprint(w, `{"enabled":true,"entries":[{"format":"text","size":42,"received":"2026-12-19T10:00:00Z","preview":"private-content"}]}`)
						return
					}
					fmt.Fprint(w, `{"enabled":true,"entries":[]}`)
				case http.MethodDelete:
					deletes.Add(1)
					w.WriteHeader(c.code)
					fmt.Fprint(w, c.response)
				default:
					t.Error("unexpected method")
				}
			}))
			defer s.Close()
			state := t.TempDir()
			for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
			m := screen{ctx: context.Background(), state: state, title: "Overview", width: 80, height: 18}
			load, fetch := m.Update(key('H'))
			ready, _ := load.Update(fetch())
			confirm, cmd := ready.Update(key('c'))
			if cmd != nil || confirm.(screen).mode != clipboardHistoryConfirm {
				t.Fatal("not an inert confirmation step")
			}
			pasted := key('y')
			pasted.Paste = true
			for _, k := range []tea.KeyMsg{{Type: tea.KeyEnter}, {Type: tea.KeyEsc}, key('n'), pasted} {
				if _, cmd := confirm.Update(k); cmd != nil {
					t.Fatal("unconfirmed action dispatched")
				}
			}
			narrow, _ := confirm.Update(tea.WindowSizeMsg{Width: 12, Height: 8})
			if _, cmd := narrow.Update(key('y')); cmd != nil {
				t.Fatal("truncated review dispatched clear-all")
			}
			for _, line := range strings.Split(narrow.View(), "\n") {
				if len(line) > 12 {
					t.Fatal("view too wide")
				}
			}
			busy, act := confirm.Update(key('y'))
			if act == nil || deletes.Load() != 0 {
				t.Fatal("confirmation incorrectly dispatched")
			}
			if _, cmd := busy.Update(key('y')); cmd != nil {
				t.Fatal("repeated confirmation dispatched")
			}
			result := act()
			done, _ := busy.Update(result)
			body := done.(screen).body
			if deletes.Load() != 1 || gets.Load() != 2 || !strings.Contains(body, c.want) || !strings.Contains(body, "history is empty") || strings.Contains(body, "private") || strings.Contains(body, "\x1b") {
				t.Fatal(body)
			}
			back, _ := done.Update(tea.KeyMsg{Type: tea.KeyEsc})
			again, _ := back.Update(result)
			if again.(screen).title != "Overview" {
				t.Fatal("stale result reopened history")
			}
		})
	}
}
