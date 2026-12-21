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
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestRecentTransfersUsesOnlyReadOnlyMetadata(t *testing.T) {
	var queueUnavailable atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("not an authenticated read")
			http.Error(w, "bad request", 400)
			return
		}
		switch r.URL.Path {
		case "/v1/queue":
			if queueUnavailable.Load() {
				http.Error(w, "private details", 500)
				return
			}
			fmt.Fprint(w, `[{"id":"older-success","peer":"laptop","status":"complete","created":"2026-12-18T10:00:00Z","paths":["private-path"]},{"id":"current","status":"queued"},{"id":"new-failure","status":"failed","peer":"phone\u001b","created":"2026-12-19T10:00:00Z","error":"private-error","text":"private-content"}]`)
		case "/v1/inbox":
			fmt.Fprint(w, `[{"name":"private-name","size":45,"received":"2026-12-19T10:00:00Z","sender":"tablet","path":"private-path"}]`)
		default:
			t.Error("unexpected route")
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := screen{ctx: context.Background(), state: state, title: "Overview", width: 90}
	open, load := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'J'}})
	if load == nil || open.(screen).title != transferHistoryTitle {
		t.Fatal("J did not open history")
	}
	reply := load()
	ready, _ := open.Update(reply)
	body := ready.(screen).body
	for _, part := range []string{"new-failure", "older-success", "Queued:", "45 bytes from", `phone\x1b`} {
		if !strings.Contains(body, part) {
			t.Errorf("missing %s from %s", part, body)
		}
	}
	if strings.Index(body, "new-failure") > strings.Index(body, "older-success") || strings.Contains(body, "current") || strings.Contains(body, "private-") || strings.Contains(body, "\x1b") {
		t.Fatal(body)
	}
	narrow, _ := ready.Update(tea.WindowSizeMsg{Width: 9, Height: 8})
	for _, line := range strings.Split(narrow.View(), "\n") {
		if len(line) > 9 {
			t.Fatal("line wider than terminal")
		}
	}
	taken, _ := ready.Update(tea.KeyMsg{Type: tea.KeyEsc})
	again, _ := taken.Update(reply)
	if again.(screen).title != "Overview" {
		t.Fatal("stale reply reopened history")
	}
	queueUnavailable.Store(true)
	var out bytes.Buffer
	if err := Run(m.ctx, state, strings.NewReader("J\nx\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Outgoing history unavailable.") || !strings.Contains(out.String(), "tablet") || strings.Contains(out.String(), "private details") {
		t.Fatal(out.String())
	}
}
