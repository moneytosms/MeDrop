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

func TestSyncWatchPauseNeedsConfirmationAndVerifiesState(t *testing.T) {
	var posts atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sync/watches" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("unexpected request")
			http.Error(w, "private address", 400)
			return
		}
		switch r.Method {
		case http.MethodGet:
			fmt.Fprintf(w, `[{"id":"b","peer":"mobile\u001b","grant":"photos","paused":%t,"source":"/secret/here"},{"id":"a","paused":false}]`, posts.Load() > 0)
		case http.MethodPost:
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 2 || body["id"] != "b" || body["action"] != "pause" {
				t.Errorf("unexpected action: %v", body)
			}
			posts.Add(1)
			fmt.Fprint(w, `{"source":"/secret/here","token":"do not show"}`)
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
	opened, fetch := m.Update(key('w'))
	if fetch == nil {
		t.Fatal("w did not open management from sync overview")
	}
	ready, _ := opened.Update(fetch())
	selected, _ := ready.Update(key('j'))
	preview, action := selected.Update(key('p'))
	if action != nil || !strings.Contains(preview.View(), "y Confirm") || !strings.Contains(preview.View(), "photos") {
		t.Fatal("pause did not open confirmation for selected row")
	}
	for _, k := range []tea.KeyMsg{key('n'), {Type: tea.KeyEsc}, {Type: tea.KeyEnter}} {
		_, action := preview.Update(k)
		if action != nil {
			t.Fatal("unconfirmed action dispatched")
		}
	}
	narrow, _ := preview.Update(tea.WindowSizeMsg{Width: 12, Height: 8})
	for _, line := range strings.Split(narrow.View(), "\n") {
		if len(line) > 12 {
			t.Fatalf("narrow preview overflowed: %q", line)
		}
	}
	busy, action := preview.Update(key('y'))
	if action == nil {
		t.Fatal("explicit confirmation did not dispatch")
	}
	if _, duplicate := busy.Update(key('y')); duplicate != nil {
		t.Fatal("duplicate action dispatched while waiting")
	}
	result := action()
	done, _ := busy.Update(result)
	view := done.View()
	if posts.Load() != 1 || !strings.Contains(view, "Watch is paused.") || strings.Contains(view, "/secret/") || strings.Contains(view, "\x1b") || strings.Contains(view, "do not show") {
		t.Fatalf("unexpected verification: %q, requests=%d", view, posts.Load())
	}
	back, _ := done.Update(tea.KeyMsg{Type: tea.KeyEsc})
	after, _ := back.Update(result)
	if after.(screen).mode == syncPauseMode {
		t.Fatal("late reply changed closed panel")
	}
}

func TestSyncPauseUnavailableDoesNotDispatch(t *testing.T) {
	m := screen{ctx: context.Background(), state: t.TempDir(), title: syncReviewTitle}
	pending, fetch := m.openSyncPause()
	next, _ := pending.Update(fetch())
	if !strings.Contains(next.View(), "Watch list unavailable.") {
		t.Fatal(next.View())
	}
	if _, cmd := next.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}); cmd != nil {
		t.Fatal("no action should be available")
	}
}
