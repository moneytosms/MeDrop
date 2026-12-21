package tui

import (
	"context"
	"encoding/json"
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

func TestTerminalRevokeSendsOnlyTheReviewedGrantRevision(t *testing.T) {
	pin, rev := strings.Repeat("a", 64), strings.Repeat("b", 64)
	var requests atomic.Int32
	var status atomic.Int32
	folder := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/sync/grants":
			_ = json.NewEncoder(w).Encode([]currentGrant{{Name: "docs", Peer: "sender", Root: folder, Pin: pin, Revision: rev}})
		case "POST /v1/sync/revoke-grant":
			requests.Add(1)
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.URL.RawQuery != "" ||
				len(body) != 2 || body["name"] != "docs" || body["expected_revision"] != rev {
				t.Error("unbound revision revoke")
			}
			if code := status.Load(); code != 0 {
				http.Error(w, "private failure", int(code))
				return
			}
			fmt.Fprint(w, `{"ok":true}`)
		default:
			t.Error("unexpected filesystem or peer route")
		}
	}))
	defer server.Close()
	state := t.TempDir()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }
	initial := screen{ctx: context.Background(), state: state, title: syncReviewTitle, width: 95, height: 26}
	open, load := initial.Update(key("R"))
	if load == nil {
		t.Fatal("missing revoke command")
	}
	list, _ := open.Update(load())
	review, _ := list.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(review.View(), pin) || !strings.Contains(review.View(), "Existing files are not deleted.") || requests.Load() != 0 {
		t.Fatal("incomplete review or premature removal")
	}
	narrow, _ := review.Update(tea.WindowSizeMsg{Width: 28, Height: 7})
	if _, cmd := narrow.Update(key("y")); cmd != nil {
		t.Fatal("truncated confirmation revoked a grant")
	}
	if _, cmd := review.Update(key("n")); cmd != nil {
		t.Fatal("decline revoked a grant")
	}
	pasted := key("y")
	pasted.Paste = true
	if _, cmd := review.Update(pasted); cmd != nil {
		t.Fatal("pasted confirmation revoked a grant")
	}
	busy, send := review.Update(key("y"))
	if send == nil {
		t.Fatal("explicit confirmation failed")
	}
	if _, again := busy.Update(key("y")); again != nil {
		t.Fatal("duplicate removal")
	}
	done, _ := busy.Update(send())
	if requests.Load() != 1 || !strings.Contains(done.View(), "Reviewed grant revoked.") {
		t.Fatal(done.View())
	}
	for _, code := range []int32{http.StatusConflict, http.StatusNotFound} {
		status.Store(code)
		busy, send = review.Update(key("y"))
		result, _ := busy.Update(send())
		if !strings.Contains(result.View(), "Could not confirm removal") || strings.Contains(result.View(), "private failure") {
			t.Fatal("a stale or private error was shown as a successful result")
		}
	}
	if requests.Load() != 3 {
		t.Fatal("expected exactly one request per confirmation")
	}
}
