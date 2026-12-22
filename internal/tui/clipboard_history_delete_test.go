package tui

import (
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

func TestDeleteOneClipboardHistoryEntry(t *testing.T) {
	const selected = "BBBBBBBBBBBBBBBB"
	const rows = `{"enabled":true,"entries":[{"id":"AAAAAAAAAAAAAAAA","format":"text","size":20,"received":"2026-12-22T01:02:03Z","preview":"hidden-first"},{"id":"BBBBBBBBBBBBBBBB","format":"png","size":51,"received":"2026-12-22T04:05:06Z","preview":"hidden-target","peer":"hidden-peer"}]}`
	runeKey := func(r rune) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
	}
	for _, tc := range []struct {
		name, receipt, want string
		status              int
	}{
		{"success", `{"deleted":1}`, "Deleted one saved", http.StatusOK},
		{"stale", "hidden-server-detail", "Could not confirm", http.StatusNotFound},
		{"bad count", `{"deleted":2}`, "Could not confirm", http.StatusOK},
		{"missing count", `{}`, "Could not confirm", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var deletes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("missing local auth")
				}
				switch {
				case req.Method == http.MethodGet && req.URL.Path == "/v1/clipboard/history":
					if tc.name == "success" && deletes.Load() == 1 {
						fmt.Fprint(w, `{"enabled":true,"entries":[{"format":"text","size":20,"received":"2026-12-22T01:02:03Z"}]}`)
					} else {
						fmt.Fprint(w, rows)
					}
				case req.Method == http.MethodDelete && req.URL.Path == "/v1/clipboard/history/"+selected && req.URL.RawQuery == "":
					deletes.Add(1)
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.receipt)
				default:
					t.Error("unexpected request method or target")
					http.NotFound(w, req)
				}
			}))
			defer srv.Close()
			state := t.TempDir()
			for name, data := range map[string]string{"control.addr": strings.TrimPrefix(srv.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(state, name), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			m := screen{ctx: t.Context(), title: clipboardHistoryTitle, state: state, width: 80, height: 15}
			loading, load := m.Update(runeKey('D'))
			if load == nil || deletes.Load() != 0 {
				t.Fatal("opening must only schedule a read")
			}
			result := load()
			left, _ := loading.Update(tea.KeyMsg{Type: tea.KeyEsc})
			left, _ = left.Update(result)
			if left.(screen).mode == historyDeleteMode {
				t.Fatal("stale load reopened the picker")
			}
			ready, _ := loading.Update(result)
			chosen, _ := ready.Update(runeKey('j'))
			review, cmd := chosen.Update(tea.KeyMsg{Type: tea.KeyEnter})
			if cmd != nil || !strings.Contains(review.View(), "entry 2 of 2") || !strings.Contains(review.View(), "51 bytes") {
				t.Fatal("second row did not open a read-only review")
			}
			for _, view := range []string{ready.View(), review.View()} {
				if strings.Contains(view, selected) || strings.Contains(view, "hidden-") {
					t.Fatal("ID, peer, or clipboard payload entered the view")
				}
			}
			paste := runeKey('y')
			paste.Paste = true
			for _, k := range []tea.KeyMsg{paste, runeKey('n'), {Type: tea.KeyEsc}, {Type: tea.KeyEnter}} {
				if _, cmd := review.Update(k); cmd != nil {
					t.Fatal("non-confirming key started deletion")
				}
			}
			narrow, _ := review.Update(tea.WindowSizeMsg{Width: 40, Height: 15})
			short, _ := review.Update(tea.WindowSizeMsg{Width: 80, Height: 5})
			for _, size := range []tea.Model{narrow, short} {
				if _, cmd := size.Update(runeKey('y')); cmd != nil || !strings.Contains(size.View(), "Resize") {
					t.Fatal("incomplete review could delete")
				}
			}
			busy, apply := review.Update(runeKey('y'))
			if apply == nil || deletes.Load() != 0 {
				t.Fatal("explicit confirmation did not schedule exactly one deletion")
			}
			if _, cmd := busy.Update(runeKey('y')); cmd != nil {
				t.Fatal("second confirmation dispatched")
			}
			done, _ := busy.Update(apply())
			if deletes.Load() != 1 || !strings.Contains(done.View(), tc.want) ||
				!strings.Contains(done.View(), "20 bytes") || strings.Contains(done.View(), "hidden-") {
				t.Fatal("wrong deletion receipt, missing adjacent row, or leaked private data")
			}
		})
	}
}

func TestHistoryDeleteEntryIDIsBoundedAndPathSafe(t *testing.T) {
	for _, id := range []string{"", "short", strings.Repeat("A", 81), "AAAAAAAAAAAAAAA/", "AAAAAAAAAAAAAAA%", "AAAAAAAAAAAAAAA0", "AAAAAAAAAAAAAAAa"} {
		if historyEntryID(id) {
			t.Fatal("accepted invalid fixture ID")
		}
	}
	if !historyEntryID("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") {
		t.Fatal("rejected valid fixture ID")
	}
}
