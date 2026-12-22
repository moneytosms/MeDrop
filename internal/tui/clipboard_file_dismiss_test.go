package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestClipboardFileDismissExactReviewedNotice(t *testing.T) {
	const noticeID = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	for _, scenario := range []string{"dismissed", "replacement", "failure", "missing receipt", "no notice", "malformed", "expired"} {
		t.Run(scenario, func(t *testing.T) {
			var changed, removed atomic.Bool
			var deletes atomic.Int32
			expires := time.Now().Add(time.Minute)
			if scenario == "expired" {
				expires = time.Now().Add(-time.Second)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/clipboard/file-requests" || r.Header.Get("Authorization") != "Bearer fixture" || r.URL.RawQuery != "" {
					t.Error("wrong local route or authentication")
				}
				switch r.Method {
				case http.MethodGet:
					if scenario == "no notice" || removed.Load() {
						fmt.Fprint(w, "[]")
						return
					}
					id := noticeID
					if changed.Load() {
						id = strings.Repeat("B", 32)
					}
					if scenario == "malformed" {
						id = "secret-malformed"
					}
					_ = json.NewEncoder(w).Encode([]map[string]any{{
						"id": id, "peer": "Lab\x1b", "expires": expires, "ticket": "private-ticket",
						"file_ref": map[string]any{"name": "review.txt", "size_bytes": 12},
					}})
				case http.MethodDelete:
					deletes.Add(1)
					var body map[string]string
					if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || body["id"] != noticeID {
						t.Error("wrong notice or broader request")
					}
					switch scenario {
					case "dismissed":
						removed.Store(true)
						fmt.Fprint(w, `{"dismissed":true}`)
					case "replacement":
						fmt.Fprint(w, `{"dismissed":false}`)
					case "missing receipt":
						fmt.Fprint(w, "{}")
					default:
						http.Error(w, "private-error", 500)
					}
				default:
					t.Error("unexpected mutation")
					w.WriteHeader(500)
				}
			}))
			defer srv.Close()
			state := t.TempDir()
			for name, value := range map[string]string{"control.addr": strings.TrimPrefix(srv.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			start := screen{ctx: t.Context(), state: state, title: clipboardFileRequestsTitle, width: 80, height: 18}
			loading, cmd := start.Update(key('D'))
			if cmd == nil {
				t.Fatal("missing explicit read")
			}
			read := cmd()
			left, _ := loading.Update(tea.KeyMsg{Type: tea.KeyEsc})
			left, _ = left.Update(read)
			if left.(screen).mode == fileDismissMode {
				t.Fatal("stale read reopened review")
			}
			review, _ := loading.Update(read)
			if scenario == "no notice" || scenario == "malformed" || scenario == "expired" {
				if _, cmd := review.Update(key('y')); cmd != nil || deletes.Load() != 0 {
					t.Fatal("invalid notice could be dismissed")
				}
				return
			}
			view := review.View()
			if !strings.Contains(view, "review.txt") || !strings.Contains(view, "12 bytes") || strings.Contains(view, noticeID) ||
				strings.Contains(view, "private-ticket") || strings.Contains(view, "\x1b") {
				t.Fatal("unsafe or incomplete review")
			}
			paste := key('y')
			paste.Paste = true
			for _, k := range []tea.KeyMsg{paste, {Type: tea.KeyEnter}} {
				if _, cmd := review.Update(k); cmd != nil {
					t.Fatal("non-confirmation dispatched")
				}
			}
			narrow, _ := review.Update(tea.WindowSizeMsg{Width: 30, Height: 10})
			short, _ := review.Update(tea.WindowSizeMsg{Width: 80, Height: 3})
			for _, m := range []tea.Model{narrow, short} {
				if _, cmd := m.Update(key('y')); cmd != nil {
					t.Fatal("incomplete review dispatched")
				}
			}
			_, _ = review.Update(key('n'))
			if deletes.Load() != 0 {
				t.Fatal("cancel mutated notice")
			}
			if scenario == "replacement" {
				changed.Store(true)
			}
			working, submit := review.Update(key('y'))
			if submit == nil || deletes.Load() != 0 {
				t.Fatal("explicit confirmation not found")
			}
			if _, cmd := working.Update(key('y')); cmd != nil {
				t.Fatal("duplicate confirmation")
			}
			result, _ := working.Update(submit())
			want := "Could not confirm"
			if scenario == "dismissed" {
				want = "Notice dismissed."
			}
			if deletes.Load() != 1 || !strings.Contains(result.View(), want) || strings.Contains(result.View(), "private-error") {
				t.Fatal("invalid or unsafe receipt")
			}
			back, refresh := result.Update(tea.KeyMsg{Type: tea.KeyEsc})
			fresh, _ := back.Update(refresh())
			if scenario == "replacement" && !strings.Contains(fresh.View(), "review.txt") {
				t.Fatal("replacement notice did not survive")
			}
		})
	}
}
