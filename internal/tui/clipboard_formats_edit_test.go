package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestClipboardFormatsReviewExactPartialStaleAndReadback(t *testing.T) {
	var writes atomic.Int32
	var images, html, fileRefs atomic.Bool
	var capBytes atomic.Int32
	capBytes.Store(65536)
	var corrupt atomic.Bool
	cfg := func() map[string]any {
		return map[string]any{"clipboard": map[string]any{
			"sync_images": images.Load(), "sync_html": html.Load(), "sync_file_refs": fileRefs.Load(), "max_payload_bytes": capBytes.Load(),
			"auto_sync": false, "paused": true, "history_enabled": false, "excluded_apps": []string{"never show label"}, "auto_target_fingerprint": "secret pin",
		}, "receiving": map[string]string{"default_dir": "unrelated secret"}}
	}
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/clipboard/auto":
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 1 || q["action"] != "status" {
				t.Error("ambient/auto policy modified")
			}
			w.Write([]byte(`{"auto_sync":false,"paused":true,"target_eligible":false,"runtime":"not_implemented"}`))
		case "GET /v1/config":
			json.NewEncoder(w).Encode(cfg())
		case "POST /v1/config":
			n := writes.Add(1)
			var q map[string]map[string]any
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 1 {
				t.Error("unexpected config patch")
			}
			p := q["clipboard"]
			if n == 1 {
				if len(p) != 2 || p["sync_html"] != true || p["max_payload_bytes"] != float64(1048576) {
					t.Error("unexpected reviewed partial patch", p)
				}
				html.Store(true)
				capBytes.Store(1048576)
			} else if n == 2 {
				if len(p) != 1 || p["sync_file_refs"] != true {
					t.Error("unexpected second partial patch", p)
				}
				if !corrupt.Load() {
					fileRefs.Store(true)
				}
			} else {
				t.Error("retry or extra patch")
			}
			json.NewEncoder(w).Encode(cfg())
		default:
			t.Error("unexpected route", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	state := t.TempDir()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, title: "Overview", width: 100, height: 28}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	run := func(cmd tea.Cmd) {
		t.Helper()
		if cmd == nil {
			t.Fatal("missing action", m.View())
		}
		step(cmd())
	}
	run(step(key("C", false)))
	if !strings.Contains(m.View(), "e Edit formats/size") {
		t.Fatal("missing shortcut", m.View())
	}
	if step(key("e", true)) != nil {
		t.Fatal("paste launched editor")
	}
	run(step(key("e", false)))
	if strings.Contains(m.View(), "never show label") || strings.Contains(m.View(), "secret pin") || strings.Contains(m.View(), "unrelated secret") {
		t.Fatal("private unrelated fields displayed")
	}
	step(key("h", false))
	step(key("b", false))
	step(tea.KeyMsg{Type: tea.KeyCtrlU})
	step(key("0", false))
	step(enter)
	if !strings.Contains(m.View(), "Enter 1 to 8388608") {
		t.Fatal("zero accepted")
	}
	step(tea.KeyMsg{Type: tea.KeyCtrlU})
	for _, c := range "1048576" {
		step(key(string(c), false))
	}
	step(enter)
	step(enter)
	v := strings.ReplaceAll(m.View(), "\n", "")
	if !strings.Contains(v, "Automatic HTML preference: false -> true") || !strings.Contains(v, "Payload limit: 65536 -> 1048576") || !strings.Contains(v, "invalidate pending automatic offers") {
		t.Fatal("incomplete review", v)
	}
	if step(key("y", true)) != nil {
		t.Fatal("pasted approval")
	}
	step(tea.WindowSizeMsg{Width: 45, Height: 12})
	if step(key("y", false)) != nil {
		t.Fatal("blind approval")
	}
	for i := 0; i < 40; i++ {
		step(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	step(tea.WindowSizeMsg{Width: 35, Height: 8})
	if step(key("y", false)) != nil {
		t.Fatal("tiny approval")
	}
	step(tea.WindowSizeMsg{Width: 100, Height: 28})
	// Unrelated concurrent image setting must not be overwritten by HTML/cap.
	images.Store(true)
	cmd := step(key("y", false))
	if cmd == nil || step(key("y", false)) != nil {
		t.Fatal("not single update")
	}
	step(cmd())
	if writes.Load() != 1 || !images.Load() || !html.Load() || capBytes.Load() != 1048576 || !strings.Contains(m.View(), "No native watcher started") {
		t.Fatal("incorrect partial save", m.View())
	}
	run(step(key("r", false)))
	step(key("h", false))
	step(enter)
	html.Store(false)
	run(step(key("y", false)))
	if writes.Load() != 1 || !strings.Contains(m.View(), "Nothing saved") {
		t.Fatal("stale reviewed value overwritten", m.View())
	}
	// A success HTTP status lacking exact changed value must remain unconfirmed.
	run(step(key("r", false)))
	step(key("f", false))
	step(enter)
	corrupt.Store(true)
	run(step(key("y", false)))
	if writes.Load() != 2 || fileRefs.Load() || !strings.Contains(m.View(), "not confirmed") {
		t.Fatal("false success on mismatched receipt", m.View())
	}
}
