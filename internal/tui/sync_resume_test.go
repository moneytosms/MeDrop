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

func TestSyncResumeMakesWritesExplicit(t *testing.T) {
	var posts atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sync/watches" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("unexpected watch request")
		}
		switch r.Method {
		case http.MethodGet:
			fmt.Fprintf(w, `[{"id":"resume-me","peer":"laptop","grant":"photos","paused":%t,"delete":true,"source":"private path"}]`, posts.Load() == 0)
		case http.MethodPost:
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 2 || q["id"] != "resume-me" || q["action"] != "resume" {
				t.Error("unexpected resume")
			}
			posts.Add(1)
			fmt.Fprint(w, `{"source":"private path"}`)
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
	m := screen{ctx: context.Background(), state: state, title: syncReviewTitle, width: 80}
	loading, read := m.Update(key('w'))
	ready, _ := loading.Update(read())
	confirm, cmd := ready.Update(key('u'))
	if cmd != nil || !strings.Contains(confirm.View(), "start a sync now") || !strings.Contains(confirm.View(), "request deletions") {
		t.Fatal(confirm.View())
	}
	for _, k := range []tea.KeyMsg{{Type: tea.KeyEnter}, {Type: tea.KeyEsc}, key('n')} {
		if _, cmd = confirm.Update(k); cmd != nil {
			t.Fatal("unconfirmed resume")
		}
	}
	busy, action := confirm.Update(key('y'))
	if action == nil || posts.Load() != 0 {
		t.Fatal("unexpected confirmation timing")
	}
	if _, cmd = busy.Update(key('y')); cmd != nil {
		t.Fatal("repeated resume")
	}
	done, _ := busy.Update(action())
	if posts.Load() != 1 || !strings.Contains(done.View(), "Watch is scheduled again.") || strings.Contains(done.View(), "private path") {
		t.Fatal(done.View())
	}
}
