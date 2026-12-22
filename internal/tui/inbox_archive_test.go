package tui

import (
	"deviceshare/internal/client"
	"encoding/json"
	tea "github.com/charmbracelet/bubbletea"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestArchiveInboxTUIExactReceiptReviewAndNoReplay(t *testing.T) {
	key := strings.Repeat("a", 64) + "-" + strings.Repeat("c", 64) + "-0"
	digest := strings.Repeat("b", 64)
	// The native key uses the sender fingerprint, transfer ID and manifest index.
	row := client.ArchivedInboxReceipt{Key: key, Digest: digest, Name: "fixture.txt", Kind: "file", Sender: "peer", Size: 12, Received: time.Now()}
	var writes atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/inbox/archived":
			json.NewEncoder(w).Encode([]client.ArchivedInboxReceipt{row})
		case "POST /v1/inbox/restore":
			writes.Add(1)
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 2 || q["transfer_key"] != key || q["expected_digest"] != digest {
				t.Error("lost exact receipt", q)
			}
			w.Write([]byte(`{"restored":true}`))
		default:
			t.Error("unexpected route")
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
	var m tea.Model = screen{ctx: t.Context(), state: state, title: "Overview", width: 150, height: 30}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	press := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	if step(press("Z", true)) != nil {
		t.Fatal("paste opened archive")
	}
	cmd := step(press("Z", false))
	if cmd == nil {
		t.Fatal("no archive panel")
	}
	step(cmd())
	step(tea.KeyMsg{Type: tea.KeyEnter})
	v := m.View()
	if !strings.Contains(v, key) || !strings.Contains(v, digest) || !strings.Contains(v, "Restore receipt visibility only") {
		t.Fatal("review missing exact metadata", v)
	}
	if step(press("y", true)) != nil {
		t.Fatal("pasted approval")
	}
	step(tea.WindowSizeMsg{Width: 45, Height: 12})
	if step(press("y", false)) != nil {
		t.Fatal("unseen approval")
	}
	for i := 0; i < 80; i++ {
		step(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	step(tea.WindowSizeMsg{Width: 35, Height: 8})
	if step(press("y", false)) != nil {
		t.Fatal("tiny approval")
	}
	step(tea.WindowSizeMsg{Width: 150, Height: 30})
	cmd = step(press("y", false))
	if cmd == nil || step(press("y", false)) != nil {
		t.Fatal("not one exact attempt")
	}
	step(cmd())
	if writes.Load() != 1 || !strings.Contains(m.View(), "Receipt restored to inbox visibility") {
		t.Fatal("wrong outcome", m.View())
	}
}
