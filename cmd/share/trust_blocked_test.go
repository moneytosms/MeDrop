package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestReviewedBlockUnblockCLI(t *testing.T) {
	pin, rev := strings.Repeat("a", 64), strings.Repeat("b", 64)
	name := "Peer\x1b[2J"
	requests := make(chan string, 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing token")
		}
		body, _ := io.ReadAll(r.Body)
		requests <- r.Method + " " + r.URL.Path + " " + string(body)
		switch r.URL.Path {
		case "/v1/peers":
			_ = json.NewEncoder(w).Encode([]map[string]string{{"name": name, "fingerprint": pin}})
		case "/v1/peers/blocked":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": name, "fingerprint": pin, "revision": rev, "blocked_at": time.Now()}})
		case "/v1/peers/block":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": name, "fingerprint": pin, "revision": rev, "blocked_at": time.Now()})
		case "/v1/peers/unblock":
			_ = json.NewEncoder(w).Encode(map[string]any{"fingerprint": pin, "revision": rev, "unblocked": true})
		default:
			t.Error("unexpected route")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	state := t.TempDir()
	for file, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "test-token"} {
		if err := os.WriteFile(filepath.Join(state, file), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		select {
		case got := <-requests:
			if got != want {
				t.Fatalf("got %q want %q", got, want)
			}
		default:
			t.Fatal("no request")
		}
	}
	empty := func() {
		t.Helper()
		select {
		case got := <-requests:
			t.Fatalf("unexpected request %q", got)
		default:
		}
	}
	run := func(args []string, answer string, machine, tty bool) (string, error) {
		var out bytes.Buffer
		err := runBlockedTrust(t.Context(), state, machine, tty, args, strings.NewReader(answer), &out,
			func(_ context.Context, _ io.Reader, out io.Writer, prompt, action string) bool {
				if !strings.Contains(prompt, pin) || !strings.Contains(action, "exact identity") || strings.Contains(prompt, "\x1b") {
					t.Fatal("unsafe or incomplete review")
				}
				_, _ = io.WriteString(out, prompt)
				return answer == "y\n"
			})
		if strings.Contains(out.String(), "\x1b") {
			t.Fatal("terminal control emitted")
		}
		return out.String(), err
	}
	for _, m := range []struct{ machine, tty bool }{{true, true}, {false, false}} {
		if _, err := run([]string{"block", name, pin}, "y\n", m.machine, m.tty); err == nil {
			t.Fatal("noninteractive mutation accepted")
		}
		empty()
	}
	for _, answer := range []string{"n\n", "\n", "y", " y\n", "yy\n", "\x1b[200~y\x1b[201~\n"} {
		if _, err := run([]string{"block", name, pin}, answer, false, true); err != nil {
			t.Fatal(err)
		}
		check("GET /v1/peers ")
		empty()
	}
	if _, err := run([]string{"block", name, rev}, "y\n", false, true); err == nil {
		t.Fatal("different pin accepted")
	}
	check("GET /v1/peers ")
	empty()
	if _, err := run([]string{"block", name, pin}, "y\n", false, true); err != nil {
		t.Fatal(err)
	}
	check("GET /v1/peers ")
	body, _ := json.Marshal(map[string]string{"name": name, "fingerprint": pin})
	check("POST /v1/peers/block " + string(body))
	empty()
	if _, err := run([]string{"unblock", pin, rev}, "n\n", false, true); err != nil {
		t.Fatal(err)
	}
	check("GET /v1/peers/blocked ")
	empty()
	if _, err := run([]string{"unblock", pin, pin}, "y\n", false, true); err == nil {
		t.Fatal("stale revision accepted")
	}
	check("GET /v1/peers/blocked ")
	empty()
	if _, err := run([]string{"unblock", pin, rev}, "y\n", false, true); err != nil {
		t.Fatal(err)
	}
	check("GET /v1/peers/blocked ")
	body, _ = json.Marshal(map[string]string{"fingerprint": pin, "revision": rev})
	check("POST /v1/peers/unblock " + string(body))
	empty()
	if _, err := run([]string{"blocked"}, "", true, false); err != nil {
		t.Fatal(err)
	}
	check("GET /v1/peers/blocked ")
	empty()
}

// Drive the actual model used by confirmBlockedTrust, not the fake route
// callback. It must not accept a key before sizing or before the last page,
// after resize, or as a paste, Alt event, or multi-character input.
func TestBlockedTrustReviewRejectsUnseenOrModifiedApproval(t *testing.T) {
	m := incomingConfirmation{syncCreateConfirmation{prompt: strings.Repeat("full fingerprint and consequences\n", 12), action: "block exact identity"}}
	step := func(msg tea.Msg) tea.Cmd {
		v, c := m.Update(msg)
		m = v.(incomingConfirmation)
		return c
	}
	y := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}
	if step(y) != nil || m.yes {
		t.Fatal("unsized review confirmed")
	}
	for _, size := range []tea.WindowSizeMsg{{Width: 31, Height: 24}, {Width: 80, Height: 7}, {Width: 45, Height: 8}} {
		step(size)
		if step(y) != nil || m.yes {
			t.Fatal("tiny or unseen review confirmed")
		}
	}
	toEnd := func() {
		pages, ok := m.pages()
		if !ok || len(pages) < 2 {
			t.Fatal("expected visible multipage review")
		}
		for m.page < len(pages)-1 {
			step(tea.KeyMsg{Type: tea.KeyRight})
		}
	}
	toEnd()
	for _, key := range []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune{'y'}, Paste: true}, {Type: tea.KeyRunes, Runes: []rune{'y'}, Alt: true}, {Type: tea.KeyRunes, Runes: []rune{'y', 'x'}}, {Type: tea.KeyRunes, Runes: []rune{'Y'}}} {
		if step(key) != nil || m.yes {
			t.Fatal("modified approval accepted")
		}
	}
	step(tea.WindowSizeMsg{Width: 46, Height: 8})
	if m.page != 0 || step(y) != nil || m.yes {
		t.Fatal("resized review retained approval")
	}
	toEnd()
	if step(y) == nil || !m.yes {
		t.Fatal("literal final page approval failed")
	}
	for _, k := range []tea.KeyMsg{{Type: tea.KeyEnter}, {Type: tea.KeyEsc}, {Type: tea.KeyRunes, Runes: []rune{'n'}}} {
		m = incomingConfirmation{syncCreateConfirmation{prompt: "review", action: "unblock exact identity"}}
		step(tea.WindowSizeMsg{Width: 80, Height: 24})
		if step(k) == nil || m.yes {
			t.Fatal("default cancellation was approval")
		}
	}
}
