package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestGuardedPeerFolderEditor(t *testing.T) {
	for _, variant := range []string{"set", "clear", "stale", "conflict", "wrong receipt", "null clear"} {
		t.Run(variant, func(t *testing.T) {
			pin, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
			tmp := t.TempDir()
			oldPath, newPath, defaultPath := filepath.Join(tmp, "old"), filepath.Join(tmp, "new"), filepath.Join(tmp, "default")
			if variant != "clear" && variant != "null clear" && variant != "stale" {
				oldPath = ""
			}
			if variant == "clear" || variant == "null clear" {
				newPath = ""
			}
			entries := map[string]any{}
			if oldPath != "" {
				oldPin := pin
				if variant == "stale" {
					oldPin = other
				}
				entries["selected"] = map[string]string{"receiving_dir": oldPath, "peer_fingerprint": oldPin}
			}
			var posts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("missing local authentication")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/config":
					_ = json.NewEncoder(w).Encode(map[string]any{"receiving": map[string]string{"default_dir": defaultPath}, "per_peer": entries})
				case "GET /v1/peers":
					_, _ = fmt.Fprintf(w, `[{"name":"selected","fingerprint":%q},{"name":"other","fingerprint":%q}]`, pin, other)
				case "POST /v1/config":
					posts.Add(1)
					var got map[string]map[string]map[string]string
					want := map[string]map[string]map[string]string{"per_peer": {"selected": {"expected_peer_fingerprint": pin, "expected_receiving_dir": oldPath, "receiving_dir": newPath}}}
					if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !reflect.DeepEqual(want, got) {
						t.Errorf("invalid scoped guard: got %#v, want %#v; %v", got, want, err)
					}
					if variant == "conflict" {
						http.Error(w, "private old path; device changed", 409)
						return
					}
					result := map[string]any{}
					if newPath != "" {
						receiptPin := pin
						if variant == "wrong receipt" {
							receiptPin = other
						}
						result["selected"] = map[string]string{"receiving_dir": newPath, "peer_fingerprint": receiptPin}
					}
					if variant == "null clear" {
						result["selected"] = nil
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"per_peer": result})
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			for name, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(tmp, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			current := receivingOptions{ConflictPolicy: "reject"}
			var m tea.Model = screen{ctx: t.Context(), state: tmp, mode: settingsMode, width: 18, height: 9, settings: settingsEditor{loaded: true, current: current, draft: current}}
			key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
			apply := func(k tea.KeyMsg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(k); return cmd }
			for _, k := range []rune{'p', 'e'} {
				c := apply(key(k))
				if c == nil {
					t.Fatalf("%c did not load", k)
				}
				m, _ = m.Update(c())
			}
			_ = apply(key('j'))
			_ = apply(tea.KeyMsg{Type: tea.KeyEnter})
			if variant == "stale" {
				if m.(screen).settings.peerEdit.phase != "choose" || posts.Load() != 0 {
					t.Fatal("stale override became editable")
				}
				return
			}
			_ = apply(tea.KeyMsg{Type: tea.KeyCtrlU})
			_ = apply(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(newPath), Paste: true})
			if c := apply(tea.KeyMsg{Type: tea.KeyEnter}); c != nil {
				t.Fatal("Enter must only stage review")
			}
			review := m.(screen).peerFolderConfirmation()
			rendered := strings.Join(review, "")
			if !strings.Contains(rendered, pin) || !strings.Contains(rendered, "selected") || !strings.Contains(rendered, "future incoming") {
				t.Fatalf("incomplete wrapped details: %q", review)
			}
			checkPath := filepath.Base(newPath)
			if newPath == "" {
				checkPath = filepath.Base(defaultPath)
			}
			if !strings.Contains(rendered, checkPath) {
				t.Fatalf("candidate folder not in review: %q", review)
			}
			if apply(key('y')) != nil {
				t.Fatal("saved before scrolling to the bottom")
			}
			for range len(review) {
				_ = apply(key('j'))
			}
			for _, line := range strings.Split(m.View(), "\n") {
				if len(line) > 18 {
					t.Fatalf("width overflow: %q", line)
				}
			}
			paste := key('y')
			paste.Paste = true
			if apply(paste) != nil || apply(tea.KeyMsg{Type: tea.KeyEnter}) != nil || posts.Load() != 0 {
				t.Fatal("paste or Enter wrote settings")
			}
			if apply(key('n')) != nil || m.(screen).settings.peerEdit.phase != "path" {
				t.Fatal("n did not return to editing")
			}
			_ = apply(tea.KeyMsg{Type: tea.KeyEnter})
			for range len(review) {
				_ = apply(tea.KeyMsg{Type: tea.KeyPgDown})
			}
			c := apply(key('y'))
			if c == nil {
				t.Fatal("save did not send confirmation")
			}
			if apply(key('y')) != nil {
				t.Fatal("duplicate confirmation while saving")
			}
			m, _ = m.Update(c())
			e := m.(screen).settings
			if posts.Load() != 1 || e.current != current || e.draft != current {
				t.Fatal("wrong POST count or default settings mutated")
			}
			expected := "Receiving folder saved"
			if variant == "clear" {
				expected = "Override removed"
			}
			if variant == "conflict" || variant == "wrong receipt" || variant == "null clear" {
				expected = "Folder change not confirmed"
			}
			if !strings.Contains(e.peerEdit.notice, expected) || strings.Contains(e.peerEdit.notice, "private") {
				t.Fatalf("unexpected result: %q", e.peerEdit.notice)
			}
			if apply(key('y')) != nil || posts.Load() != 1 {
				t.Fatal("result silently retried")
			}
		})
	}
}
