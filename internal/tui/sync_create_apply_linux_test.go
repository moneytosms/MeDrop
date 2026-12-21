//go:build linux && !android

package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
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

func TestReviewedCreateOnlySendsFrozenBytesAfterDeliberateReview(t *testing.T) {
	dir, state := t.TempDir(), t.TempDir()
	pin, rev, token := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	body := []byte("only the reviewed snapshot")
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	const basename = "proof.txt"
	path := filepath.Join(dir, basename)
	var checks, preps, writes atomic.Int32
	var lose atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing loopback auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "paired", Pin: pin}})
		case "POST /v1/sync/review-create":
			checks.Add(1)
			var q client.SyncCreateReviewRequest
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.Peer != "paired" ||
				q.Pin != pin || q.Grant != "scoped" || q.Name != basename || q.Source != dir {
				t.Errorf("wrong metadata selection: %+v (%v)", q, err)
			}
			json.NewEncoder(w).Encode(map[string]any{
				"peer": "paired", "target_fingerprint": pin, "grant": "scoped", "grant_revision": rev,
				"relative_path": basename, "size_bytes": len(body), "destination_state": "absent",
				"source_content_verified": false, "observed_at": time.Now().UTC(),
			})
		case "POST /v1/sync/prepare-create":
			preps.Add(1)
			var q client.ReviewedCreateRequest
			err := json.NewDecoder(r.Body).Decode(&q)
			want := client.ReviewedCreateRequest{Peer: "paired", Pin: pin, Grant: "scoped",
				Revision: rev, Name: basename, Size: int64(len(body)), Digest: digest}
			if err != nil || q != want {
				t.Errorf("wrong prepare: %+v (%v)", q, err)
			}
			json.NewEncoder(w).Encode(struct {
				client.ReviewedCreateRequest
				Token   string    `json:"token"`
				Expires time.Time `json:"expires_at"`
			}{q, token, time.Now().UTC().Add(time.Minute)})
		case "PUT /v1/sync/apply-create":
			writes.Add(1)
			got, err := io.ReadAll(r.Body)
			if err != nil || string(got) != string(body) || r.Header.Get("X-Sync-Create-Token") != token ||
				r.ContentLength != int64(len(body)) || r.URL.RawQuery != "" {
				t.Error("apply did not send exactly the prepared snapshot")
			}
			if lose.Load() {
				http.Error(w, "private daemon detail", http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"created":true}`))
		default:
			t.Errorf("unexpected route: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	for key, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, key), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	var m tea.Model
	update := func(msg tea.Msg) tea.Cmd {
		var c tea.Cmd
		m, c = m.Update(msg)
		return c
	}
	start := func() {
		t.Helper()
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		m = screen{ctx: t.Context(), state: state, title: syncReviewTitle, width: 101, height: 26}
		cmd := update(key("A", false))
		if cmd == nil {
			t.Fatal("did not open apply flow")
		}
		update(cmd())
		update(enter)
		update(key("scoped", false))
		update(enter)
		update(key(dir, true))
		update(enter)
		update(key(basename, true))
		update(enter)
		if update(key("y", true)) != nil || update(enter) != nil {
			t.Fatal("non-deliberate prepare")
		}
		cmd = update(key("y", false))
		if cmd == nil || update(key("y", false)) != nil {
			t.Fatal("prepare not issued exactly once")
		}
		update(cmd())
		if m.(screen).syncDraft.phase != "apply-review" {
			t.Fatal(m.View())
		}
	}
	start()
	view := m.View()
	for _, v := range []string{pin, rev, basename, digest, "Never replaces", "y Create"} {
		if !strings.Contains(view, v) {
			t.Errorf("view omitted %s", v)
		}
	}
	if strings.Contains(view, token) {
		t.Fatal("showed private ticket")
	}
	if update(key("y", true)) != nil || update(enter) != nil || writes.Load() != 0 {
		t.Fatal("paste or Enter attempted write")
	}
	update(tea.WindowSizeMsg{Width: 25, Height: 8})
	if update(key("y", false)) != nil {
		t.Fatal("offscreen approval after resize")
	}
	for next := 0; next < 100; next++ {
		update(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	update(tea.WindowSizeMsg{Width: 24, Height: 7})
	if update(key("y", false)) != nil {
		t.Fatal("very small terminal approved write")
	}
	update(tea.WindowSizeMsg{Width: 101, Height: 26})
	if err := os.WriteFile(path, []byte("now different"), 0600); err != nil {
		t.Fatal(err)
	}
	c := update(key("y", false))
	if c == nil || update(key("y", false)) != nil || writes.Load() != 0 {
		t.Fatal("explicit apply was not queued once")
	}
	update(c())
	if writes.Load() != 1 || !strings.Contains(m.View(), "Recipient confirmed") || update(key("y", false)) != nil {
		t.Fatal(m.View())
	}
	start()
	update(key("n", false))
	if writes.Load() != 1 || !strings.Contains(m.View(), "Canceled") {
		t.Fatal(m.View())
	}
	start()
	update(applyCreateExpired(m.(screen).request))
	if update(key("y", false)) != nil || writes.Load() != 1 || !strings.Contains(m.View(), "Review expired") {
		t.Fatal(m.View())
	}
	start()
	lose.Store(true)
	update(update(key("y", false))())
	if writes.Load() != 2 || !strings.Contains(m.View(), "Check the destination") ||
		strings.Contains(m.View(), "private daemon") || update(key("y", false)) != nil ||
		checks.Load() != 4 || preps.Load() != 4 {
		t.Fatal(m.View())
	}
}
