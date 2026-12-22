//go:build linux && !android

package tui

import (
	"crypto/sha256"
	"deviceshare/internal/client"
	"encoding/hex"
	"encoding/json"
	tea "github.com/charmbracelet/bubbletea"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReviewedAlternateCopyUsesOriginalFrozenBytesAndNewName(t *testing.T) {
	dir, state := t.TempDir(), t.TempDir()
	pin, rev, token := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	body := []byte("original file contents")
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	source, dest := "original.txt", "alternate.txt"
	if err := os.WriteFile(filepath.Join(dir, source), body, 0600); err != nil {
		t.Fatal(err)
	}
	// The alternative name may also exist locally, with unrelated data. Never read it.
	if err := os.WriteFile(filepath.Join(dir, dest), []byte("wrong local source"), 0600); err != nil {
		t.Fatal(err)
	}
	var reviews, prepares, writes atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing local auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "paired", Pin: pin}})
		case "POST /v1/sync/review-create":
			reviews.Add(1)
			var q client.SyncCreateReviewRequest
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Peer != "paired" || q.Pin != pin || q.Grant != "scoped" || q.Source != dir || q.SourceName != source || q.Name != dest {
				t.Errorf("wrong alternate metadata request %+v", q)
			}
			json.NewEncoder(w).Encode(map[string]any{"peer": "paired", "target_fingerprint": pin, "grant": "scoped", "grant_revision": rev, "relative_path": dest, "source_name": source, "size_bytes": len(body), "destination_state": "absent", "source_content_verified": false, "observed_at": time.Now().UTC()})
		case "POST /v1/sync/prepare-create":
			prepares.Add(1)
			var q client.ReviewedCreateRequest
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Name != dest || q.Pin != pin || q.Revision != rev || q.Digest != digest || q.Size != int64(len(body)) {
				t.Errorf("wrong frozen prepare %+v", q)
			}
			json.NewEncoder(w).Encode(struct {
				client.ReviewedCreateRequest
				Token   string    `json:"token"`
				Expires time.Time `json:"expires_at"`
			}{q, token, time.Now().UTC().Add(time.Minute)})
		case "PUT /v1/sync/apply-create":
			writes.Add(1)
			got, e := io.ReadAll(r.Body)
			if e != nil || string(got) != string(body) || r.Header.Get("X-Sync-Create-Token") != token {
				t.Error("wrong frozen body")
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"created":true}`))
		default:
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, title: syncReviewTitle, width: 110, height: 32}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	cmd := step(key("A", false))
	if cmd == nil {
		t.Fatal("no apply flow")
	}
	step(cmd())
	step(enter)
	step(key("scoped", false))
	step(enter)
	step(key(dir, true))
	step(enter)
	step(key(source, true))
	step(tea.KeyMsg{Type: tea.KeyCtrlR})
	if !strings.Contains(m.View(), "New recipient basename") {
		t.Fatal(m.View())
	}
	step(key(source, true))
	step(enter)
	if m.(screen).syncDraft.phase != "destination" {
		t.Fatal("same-name alternate accepted")
	}
	step(tea.KeyMsg{Type: tea.KeyCtrlU})
	step(key(dest, true))
	step(enter)
	if !strings.Contains(m.View(), source) || !strings.Contains(m.View(), dest) || reviews.Load() != 0 {
		t.Fatal(m.View())
	}
	if step(key("y", true)) != nil {
		t.Fatal("pasted prepare")
	}
	prep := step(key("y", false))
	if prep == nil {
		t.Fatal("prepare unavailable", m.View())
	}
	step(prep())
	if !strings.Contains(m.View(), source) || !strings.Contains(m.View(), dest) || !strings.Contains(m.View(), digest) || strings.Contains(m.View(), token) || writes.Load() != 0 {
		t.Fatal("bad review", m.View())
	}
	if err := os.WriteFile(filepath.Join(dir, source), []byte("changed after review"), 0600); err != nil {
		t.Fatal(err)
	}
	step(tea.WindowSizeMsg{Width: 24, Height: 7})
	if step(key("y", false)) != nil {
		t.Fatal("blind apply")
	}
	step(tea.WindowSizeMsg{Width: 110, Height: 32})
	if step(key("y", true)) != nil {
		t.Fatal("pasted apply")
	}
	apply := step(key("y", false))
	if apply == nil || step(key("y", false)) != nil {
		t.Fatal("not single apply")
	}
	step(apply())
	if reviews.Load() != 1 || prepares.Load() != 1 || writes.Load() != 1 || !strings.Contains(m.View(), "No existing file was replaced") {
		t.Fatal(m.View())
	}
}
