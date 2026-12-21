package tui

import (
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

func TestReviewPeerFoldersReadOnly(t *testing.T) {
	var requests atomic.Int32
	var badConfig, offlinePeers atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(405)
			return
		}
		switch r.URL.Path {
		case "/v1/config":
			if badConfig.Load() {
				fmt.Fprint(w, `{"receiving":{"default_dir":""},"per_peer":null}`)
				return
			}
			fmt.Fprint(w, `{"receiving":{"default_dir":""},"per_peer":{"lab\u001b":{"receiving_dir":"/drop\u001b"},"old":{"receiving_dir":"/staged"}},"clipboard":{"excluded_apps":["unrelated-value"]}}`)
		case "/v1/peers":
			if offlinePeers.Load() {
				w.WriteHeader(503)
				return
			}
			fmt.Fprint(w, `[{"name":"lab\u001b","fingerprint":"hidden-pin"},{"name":"laptop"}]`)
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	state := t.TempDir()
	for file, content := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, file), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	current := receivingOptions{ConflictPolicy: "reject"}
	m := screen{ctx: t.Context(), state: state, mode: settingsMode, width: 12, height: 7,
		settings: settingsEditor{loaded: true, current: current, draft: current}}
	key := func(v rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{v}} }
	next, cmd := m.Update(key('p'))
	if cmd == nil {
		t.Fatal("review did not issue the authenticated read")
	}
	reply := cmd()
	next, _ = next.Update(reply)
	lines := strings.Join(next.(screen).settings.peerReview.lines, "\n")
	for _, want := range []string{"Default: Daemon-managed inbox", `"lab\x1b"`, `Override: "/drop\x1b"`, "Inherits: Daemon-managed inbox", "Not currently paired"} {
		if !strings.Contains(lines, want) {
			t.Errorf("expected %q in %q", want, lines)
		}
	}
	if strings.ContainsAny(lines, "\x1b\r") || strings.Contains(lines, "unrelated-value") || strings.Contains(lines, "hidden-pin") {
		t.Fatal("unsafe or unrelated settings rendered")
	}
	if strings.Index(lines, `"lab\x1b"`) >= strings.Index(lines, `"laptop"`) || strings.Index(lines, `"laptop"`) >= strings.Index(lines, `"old"`) {
		t.Fatal("peer names should remain in stable order")
	}
	for _, line := range strings.Split(next.View(), "\n") {
		if len(line) > m.width {
			t.Fatal("narrow review overflows")
		}
	}
	next, _ = next.Update(key('j'))
	if next.(screen).settings.peerReview.offset != 1 {
		t.Fatal("down did not scroll")
	}
	next, _ = next.Update(key('k'))
	if next.(screen).settings.peerReview.offset != 0 {
		t.Fatal("up did not scroll back")
	}
	next, cmd = next.Update(key('s'))
	if cmd != nil || requests.Load() != 2 {
		t.Fatal("read-only review allowed a save or extra read")
	}
	next, _ = next.Update(tea.KeyMsg{Type: tea.KeyEsc})
	next, _ = next.Update(reply)
	editor := next.(screen).settings
	if editor.peerReview.active || editor.current != current || editor.draft != current {
		t.Fatal("closing review lost the original settings or accepted a stale result")
	}
	dirty := next.(screen)
	dirty.settings.draft.PreserveTimes = true
	next, cmd = dirty.Update(key('p'))
	if cmd != nil || next.(screen).settings.peerReview.active {
		t.Fatal("review opened over a pending edit")
	}

	offlinePeers.Store(true)
	lines = strings.Join(readReceivingPeerReview(t.Context(), state), "\n")
	if !strings.Contains(lines, "Paired-device list unavailable") || !strings.Contains(lines, "Override:") || strings.Contains(lines, "Not currently paired") {
		t.Fatalf("peer-list error was not distinct from an empty list: %s", lines)
	}
	badConfig.Store(true)
	lines = strings.Join(readReceivingPeerReview(t.Context(), state), "\n")
	if lines != "Receiving folder settings unavailable." {
		t.Fatalf("invalid config was silently presented as default: %s", lines)
	}
}
