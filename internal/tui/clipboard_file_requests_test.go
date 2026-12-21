package tui

import (
	"bytes"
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

func fileRequestFixture(expiry string) string {
	return fmt.Sprintf(`[{"id":"never-display-id","peer":"Lab\u001b","token":"never-display-token","file_ref":{"name":"caf\u00e9.txt","size_bytes":0,"path":"/hidden/path"},"expires":%q}]`, expiry)
}

func TestFormatClipboardFileRequests(t *testing.T) {
	const expiry = "2026-12-21T16:00:00Z"
	now, err := time.Parse(time.RFC3339, expiry)
	if err != nil {
		t.Fatal(err)
	}
	raw := fileRequestFixture(expiry)
	v := formatClipboardFileRequests([]byte(raw), now.Add(-time.Second))
	for _, phrase := range []string{`"Lab\x1b"`, `"caf\u00e9.txt"`, "Declared size: 0 bytes", expiry, "Review only."} {
		if !strings.Contains(v, phrase) {
			t.Errorf("missing %q in %q", phrase, v)
		}
	}
	for _, value := range []string{"never-display", "/hidden/path", "\x1b"} {
		if strings.Contains(v, value) {
			t.Errorf("display exposed %q", value)
		}
	}
	for _, fixture := range []string{raw, "[]"} {
		if got := formatClipboardFileRequests([]byte(fixture), now); got != "No pending clipboard file requests." {
			t.Errorf("empty or expired response: %q", got)
		}
	}
	for _, fixture := range []string{
		"null", "{}", "[{},{}]", "[",
		strings.Replace(raw, "caf\\u00e9.txt", "../private", 1),
		strings.Replace(raw, `"size_bytes":0`, `"size_bytes":-1`, 1),
		strings.Replace(raw, `"size_bytes":0`, `"size_bytes":null`, 1),
		strings.Replace(raw, expiry, "not a deadline", 1),
		strings.Repeat(" ", 16<<10) + "[]",
	} {
		if got := formatClipboardFileRequests([]byte(fixture), now.Add(-time.Second)); got != unavailableFileRequests {
			t.Errorf("invalid fixture exposed a result: %q", got)
		}
	}
}

func TestClipboardFileRequestsViewAndFallbackOnlyRead(t *testing.T) {
	var reads atomic.Int32
	var offline atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/clipboard/file-requests" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		reads.Add(1)
		if offline.Load() {
			http.Error(w, "private debug message", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, fileRequestFixture(time.Now().Add(time.Minute).UTC().Format(time.RFC3339)))
	}))
	defer server.Close()
	state := t.TempDir()
	for path, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, path), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := screen{ctx: t.Context(), state: state, mode: "", title: "Overview", width: 96, height: 24}
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	next, cmd := m.Update(key('F'))
	if cmd == nil {
		t.Fatal("file requests view did not issue a read")
	}
	snapshot := cmd()
	next, _ = next.Update(snapshot)
	if !strings.Contains(next.View(), "Review only.") || !strings.Contains(next.View(), "F Refresh") {
		t.Fatalf("view was missing its read-only controls: %q", next.View())
	}
	for _, r := range []rune{'y', 'd', 's'} {
		next, cmd = next.Update(key(r))
		if r == 's' {
			// The global status shortcut leaves the read-only view; not a file action.
			if cmd == nil {
				t.Fatal("expected the status shortcut")
			}
			break
		}
		if cmd != nil {
			t.Fatal("file requests view accepted a write key")
		}
	}
	next = m
	next, cmd = next.Update(key('F'))
	current := cmd()
	next, _ = next.Update(current)
	next, _ = next.Update(tea.WindowSizeMsg{Width: 12, Height: 7})
	for _, line := range strings.Split(next.View(), "\n") {
		if len(line) > 12 {
			t.Errorf("view overflowed: %q", line)
		}
	}
	next, _ = next.Update(tea.KeyMsg{Type: tea.KeyEsc})
	next, _ = next.Update(current)
	if next.(screen).title != "Overview" {
		t.Fatal("late result reopened the view")
	}
	var out bytes.Buffer
	if err := Run(t.Context(), state, strings.NewReader("F\nx\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Review only.") || strings.Contains(out.String(), "never-display") || reads.Load() != 3 {
		t.Fatal("unexpected REPL output or extra daemon operation")
	}
	offline.Store(true)
	if got := describeClipboardFileRequests(t.Context(), state); got != unavailableFileRequests {
		t.Fatalf("daemon error was not safely summarized: %q", got)
	}
}
