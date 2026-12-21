package tui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSyncReviewUsesOnlyAuthenticatedReads(t *testing.T) {
	calls := make(chan string, 4)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.URL.Path
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("expected authenticated read")
		}
		switch r.URL.Path {
		case "/v1/sync/grants":
			_, _ = io.WriteString(w, `[{"name":"photos\u001b","peer":"laptop","root":"private-path","allow_delete":true}]`)
		case "/v1/sync/watches":
			_, _ = io.WriteString(w, `[{"id":"watch-one","peer":"laptop","grant":"photos","interval_seconds":60,"last_error":"private-error"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	m := screen{ctx: t.Context(), state: state, width: 19, height: 9}
	loaded, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	if cmd == nil {
		t.Fatal("no review command")
	}
	next, _ := loaded.Update(cmd())
	got := next.(screen)
	if got.title != syncReviewTitle || !strings.Contains(got.body, "last attempt failed") || !strings.Contains(got.body, "Allow delete: true") || strings.Contains(got.body, "\x1b") || strings.Contains(got.body, "private-") {
		t.Fatalf("unexpected output: %q", got.body)
	}
	for _, line := range got.scrollLines() {
		if len(line) > 19 {
			t.Fatal("narrow view overflow")
		}
	}
	if len(calls) != 2 || <-calls != "/v1/sync/grants" || <-calls != "/v1/sync/watches" {
		t.Fatal("unexpected routes")
	}
	back, _ := got.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if back.(screen).title == syncReviewTitle {
		t.Fatal("escape did not return")
	}
}
func TestSyncReviewPartialFailure(t *testing.T) {
	got := formatSyncReview(nil, false, []syncReviewWatch{}, true)
	if !strings.Contains(got, "Unavailable") || !strings.Contains(got, "No outgoing watches") {
		t.Fatal("partial failure not separated")
	}
}
