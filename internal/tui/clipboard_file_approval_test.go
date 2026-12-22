package tui

import (
	"encoding/json"
	"fmt"
	"io"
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

func TestClipboardFileApprovalRequiresFreshLocalSelectionAndConfirmation(t *testing.T) {
	for _, mode := range []string{"accepted", "notice changed", "file replaced", "same size and mtime", "invalid receipt"} {
		t.Run(mode, func(t *testing.T) {
			const noticeID = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
			var changed atomic.Bool
			var posts atomic.Int32
			expiry := time.Now().UTC().Add(time.Minute)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("file request did not use the local authorization")
					http.Error(w, "invalid", 401)
					return
				}
				switch {
				case r.Method == "GET" && r.URL.Path == "/v1/clipboard/file-requests":
					id := noticeID
					if changed.Load() && mode == "notice changed" {
						id = strings.Repeat("A", len(noticeID))
					}
					_ = json.NewEncoder(w).Encode([]map[string]any{{
						"id": id, "peer": "lab", "expires": expiry,
						"file_ref": map[string]any{"name": "chosen.txt", "size_bytes": 5},
					}})
				case r.Method == "POST" && r.URL.Path == "/v1/clipboard/file-requests/approve":
					posts.Add(1)
					body, err := io.ReadAll(io.LimitReader(r.Body, 6))
					if err != nil || string(body) != "hello" || r.ContentLength != 5 ||
						r.URL.Query().Get("id") != noticeID || r.Header.Get("Content-Type") != "application/octet-stream" {
						t.Error("approved upload did not match the reviewed request and file")
					}
					w.WriteHeader(http.StatusAccepted)
					id := strings.Repeat("a", 64)
					if mode == "invalid receipt" {
						id = "do not display raw error"
					}
					fmt.Fprintf(w, `{"transfer_id":%q}`, id)
				default:
					t.Errorf("unexpected request method or route: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(500)
				}
			}))
			defer server.Close()

			state := t.TempDir()
			for name, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(t.TempDir(), "chosen.txt")
			if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
				t.Fatal(err)
			}
			key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
			initial := screen{ctx: t.Context(), state: state, title: clipboardFileRequestsTitle, width: 120, height: 28}
			next, cmd := initial.Update(key('a'))
			if cmd == nil {
				t.Fatal("no request loaded for explicit review")
			}
			next, _ = next.Update(cmd())
			if next.(screen).fileApproval.path != "" || next.(screen).fileApproval.phase != "path" {
				t.Fatal("request supplied a source rather than starting with an empty local path")
			}
			next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
			if cmd != nil || next.(screen).fileApproval.phase != "path" {
				t.Fatal("empty path staged or sent")
			}
			next, _ = next.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(path), Paste: true})
			next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
			if cmd == nil || next.(screen).fileApproval.phase != "preparing" {
				t.Fatal("selection must asynchronously stage but not send")
			}
			prepared := cmd()
			cancelled, _ := next.Update(tea.KeyMsg{Type: tea.KeyEsc})
			cancelled, _ = cancelled.Update(prepared)
			if cancelled.(screen).mode == fileApprovalMode {
				t.Fatal("canceled preparation reopened review")
			}
			next, _ = next.Update(prepared)
			if next.(screen).fileApproval.phase != "confirm" || !strings.Contains(next.View(), "SHA256:") {
				t.Fatal("review lacks exact file digest")
			}

			for _, k := range []tea.KeyMsg{{Type: tea.KeyEnter}, {Type: tea.KeyRunes, Runes: []rune{'y'}, Paste: true}, key('n')} {
				_, action := next.Update(k)
				if action != nil {
					t.Fatal("a non-confirmation key could send")
				}
			}
			cancelled, _ = next.Update(tea.KeyMsg{Type: tea.KeyEsc})
			if cancelled.(screen).mode == fileApprovalMode {
				t.Fatal("Esc did not close the review")
			}
			narrow, _ := next.Update(tea.WindowSizeMsg{Width: 12, Height: 7})
			_, action := narrow.Update(key('y'))
			if action != nil {
				t.Fatal("queued before the narrow review reached the selected path")
			}
			for _, line := range strings.Split(narrow.View(), "\n") {
				if len(line) > 12 {
					t.Fatal("narrow review overflowed")
				}
			}
			if posts.Load() != 0 {
				t.Fatal("queued before explicit confirmation")
			}
			changed.Store(true)
			if mode == "same size and mtime" {
				info, e := os.Stat(path)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, []byte("other"), 0600); e != nil {
					t.Fatal(e)
				}
				if e = os.Chtimes(path, info.ModTime(), info.ModTime()); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "file replaced" {
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			next, cmd = next.Update(key('y'))
			if cmd == nil || next.(screen).fileApproval.phase != "working" {
				t.Fatal("literal y failed to start the approved path")
			}
			if _, again := next.Update(key('y')); again != nil {
				t.Fatal("confirmation could submit twice")
			}
			done := cmd()
			next, _ = next.Update(done)
			result := next.View()
			want := "Could not confirm queuing."
			count := int32(0)
			switch mode {
			case "accepted":
				want, count = "Queued for transfer. Not yet delivered", 1
			case "invalid receipt":
				count = 1
			case "notice changed":
				want = "No file was submitted."
			}
			if posts.Load() != count || !strings.Contains(result, want) ||
				strings.Contains(result, noticeID) || strings.Contains(result, "do not display raw error") {
				t.Fatalf("incorrect or unsafe approval result: %q posts=%d", result, posts.Load())
			}
			next, _ = next.Update(tea.KeyMsg{Type: tea.KeyEsc})
			next, _ = next.Update(done)
			if next.(screen).mode == fileApprovalMode {
				t.Fatal("stale completion reopened approval")
			}
		})
	}
}

func TestFileApprovalReviewResizeRestartsPage(t *testing.T) {
	m := screen{mode: fileApprovalMode, width: 80, height: 24, fileApproval: fileApproval{phase: "confirm", page: 7}}
	next, cmd := m.Update(tea.WindowSizeMsg{Width: 42, Height: 10})
	if cmd != nil || next.(screen).fileApproval.page != 0 {
		t.Fatal("resize retained unseen review page")
	}
}
