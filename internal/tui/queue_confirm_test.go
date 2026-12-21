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
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestQueueDestructiveActionsRequireConfirmation(t *testing.T) {
	calls := make(chan map[string]string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]string
		if r.Method != http.MethodPost || r.URL.Path != "/v1/queue" || r.Header.Get("Authorization") != "Bearer fixture" || json.NewDecoder(r.Body).Decode(&payload) != nil {
			t.Error("unexpected queue request")
			http.Error(w, "unexpected request", 400)
			return
		}
		calls <- payload
		fmt.Fprint(w, "{}")
	}))
	defer server.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(k rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{k}} }
	for k, action := range map[rune]string{'c': "cancel", 'd': "discard"} {
		m := screen{ctx: context.Background(), state: state, mode: "queue actions", choices: []choice{{Label: "first", Value: "one"}, {Label: "second\x1b[31m", Value: "two"}}, page: 1, width: 80}
		next, cmd := m.Update(key(k))
		if cmd != nil || next.(screen).mode != queueConfirmMode {
			t.Fatalf("%s did not ask for confirmation", action)
		}
		view := next.View()
		if !strings.Contains(view, "Action: "+action) || !strings.Contains(view, "second") || strings.Contains(view, "\x1b") {
			t.Fatalf("missing or unsafe selection: %q", view)
		}
		narrow, _ := next.Update(tea.WindowSizeMsg{Width: 12, Height: 8})
		for _, line := range strings.Split(narrow.View(), "\n") {
			if len(line) > 12 {
				t.Fatalf("line exceeds width: %q", line)
			}
		}
		refused, cmd := next.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if cmd != nil || refused.(screen).mode != "queue actions" || refused.(screen).page != 1 {
			t.Fatal("Escape must return to the same queue row without a request")
		}
		unchanged, cmd := next.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if cmd != nil || unchanged.(screen).mode != queueConfirmMode {
			t.Fatal("Enter must not confirm a destructive queue action")
		}
		_, cmd = next.Update(key('y'))
		if cmd == nil {
			t.Fatal("explicit confirmation did not dispatch")
		}
		if result := cmd().(reply); result.body != "{}" {
			t.Fatalf("queue action failed: %q", result.body)
		}
		select {
		case payload := <-calls:
			if payload["id"] != "two" || payload["action"] != action {
				t.Fatalf("wrong action or queue row: %v", payload)
			}
		default:
			t.Fatal("no queue request received")
		}
	}
}
