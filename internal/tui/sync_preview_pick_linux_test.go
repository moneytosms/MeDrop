package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func TestDryRunCandidateHandoffUsesFreshPinnedMetadata(t *testing.T) {
	state, dir := t.TempDir(), t.TempDir()
	name := "real café.txt"
	pin := strings.Repeat("a", 64)
	var calls atomic.Int32
	var altered atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/sync/review-create" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("incorrect or write request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var req client.SyncCreateReviewRequest
		want := client.SyncCreateReviewRequest{Peer: "paired", Pin: pin, Grant: "docs", Source: dir, Name: name}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req != want {
			t.Errorf("wrong saved selection: %+v, err %v", req, err)
		}
		if altered.Load() {
			json.NewEncoder(w).Encode(map[string]any{
				"peer": "paired", "target_fingerprint": pin, "grant": "docs", "grant_revision": pin,
				"relative_path": name, "size_bytes": 5, "destination_state": "absent",
				"source_content_verified": false, "observed_at": time.Now().UTC(),
			})
			return
		}
		http.Error(w, "a private daemon path", http.StatusConflict)
	}))
	defer s.Close()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	files := []map[string]any{
		{"path": "nested/x.txt", "status": "create", "bytes": 1},
		{"path": "docs.txt", "status": "update", "bytes": 1},
		{"path": "old.txt", "status": "unchanged", "bytes": 1},
		{"path": "big.txt", "status": "create", "bytes": client.MaxReviewedCreateBytes + 1},
		{"path": "reserved/AUX", "status": "create", "bytes": 1},
		{"path": "COM1.txt", "status": "create", "bytes": 1},
		{"path": "/absolute.txt", "status": "create", "bytes": 1},
		{"path": "../parent.txt", "status": "create", "bytes": 1},
		{"path": "soft\u200dhint.txt", "status": "create", "bytes": 1},
		{"path": strings.Repeat("é", 100) + ".txt", "status": "create", "bytes": 1},
		{"path": "missing-size.txt", "status": "create"},
		{"path": "duplicate.txt", "status": "create", "bytes": 1},
		{"path": "duplicate.txt", "status": "unchanged", "bytes": 0},
		{"path": name, "status": "create", "bytes": 4},
		{"path": "second.txt", "status": "create", "bytes": 0},
	}
	for i := len(files); i < maxSyncPreviewRows; i++ {
		files = append(files, map[string]any{"path": fmt.Sprintf("unchanged%d", i), "status": "unchanged", "bytes": 0})
	}
	files = append(files, map[string]any{"path": "not-displayed.txt", "status": "create", "bytes": 8})
	body, _ := json.Marshal(map[string]any{"bytes": 1, "files": files})
	lines, notice, candidates := decodeSyncPreview(body)
	if notice != "" || len(candidates) != 2 || candidates[0] != (syncPreviewCandidate{name, 4}) ||
		candidates[1] != (syncPreviewCandidate{"second.txt", 0}) {
		t.Fatalf("wrong eligible names: %v %s", candidates, notice)
	}
	var m tea.Model
	reset := func() {
		m = screen{ctx: t.Context(), state: state, title: syncReviewTitle, mode: syncDraftMode,
			width: 90, height: 24, syncDraft: syncDraft{phase: "result", peers: []syncDraftPeer{{Name: "paired", Pin: pin}},
				grant: "docs", previewSource: dir, previewLines: lines, previewCandidates: candidates}}
	}
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	next := func(msg tea.Msg) tea.Cmd {
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		return cmd
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	reset()
	if next(key("p", true)) != nil || m.(screen).syncDraft.phase != "result" {
		t.Fatal("paste opened selector")
	}
	if next(key("p", false)) != nil || !strings.Contains(m.View(), `"real caf\u00e9.txt"`) {
		t.Fatal(m.View())
	}
	next(key("j", false))
	if !strings.Contains(m.View(), "second.txt") {
		t.Fatal(m.View())
	}
	next(tea.KeyMsg{Type: tea.KeyEsc})
	if m.(screen).syncDraft.phase != "result" {
		t.Fatal("could not return to preview")
	}
	for i := int32(1); i <= 2; i++ {
		reset()
		next(key("p", false))
		pasteEnter := enter
		pasteEnter.Paste = true
		if next(pasteEnter) != nil || m.(screen).syncDraft.phase != "preview-pick" {
			t.Fatal("pasted selection was accepted")
		}
		next(tea.WindowSizeMsg{Width: 24, Height: 7})
		if next(enter) != nil || m.(screen).syncDraft.phase != "preview-pick" {
			t.Fatal("truncated selection was accepted")
		}
		next(tea.WindowSizeMsg{Width: 90, Height: 24})
		if next(enter) != nil || m.(screen).syncDraft.phase != "confirm" || !strings.Contains(m.View(), "y Prepare") ||
			!strings.Contains(m.View(), pin) || calls.Load() != i-1 {
			t.Fatal("selection did not just prefill guarded review")
		}
		if next(enter) != nil || next(key("y", true)) != nil || calls.Load() != i-1 {
			t.Fatal("non-deliberate preparation")
		}
		cmd := next(key("y", false))
		if cmd == nil {
			t.Fatal("explicit prepare did not run")
		}
		next(cmd())
		if !strings.Contains(m.View(), "No file was sent.") || strings.Contains(m.View(), "private daemon") || calls.Load() != i ||
			next(key("y", false)) != nil {
			t.Fatal("stale preview did not fail closed")
		}
		altered.Store(true)
	}
}
