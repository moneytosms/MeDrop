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
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func TestBlockedTrustTUIReviewAndStaleReceipt(t *testing.T) {
	state := t.TempDir()
	pin, rev, newRev := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	name := "Peer\x1b[2J"
	var posts atomic.Int32
	var stale atomic.Bool
	var blocked atomic.Bool
	peer := trustPeer{Name: name, Address: "127.0.0.1:1", Fingerprint: pin}
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing control auth")
		}
		b := client.BlockedPeer{Name: name, Fingerprint: pin, Revision: rev, BlockedAt: time.Now()}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			rows := []trustPeer{}
			if !blocked.Load() {
				rows = append(rows, peer)
			}
			_ = json.NewEncoder(w).Encode(rows)
		case "GET /v1/peers/blocked":
			rows := []client.BlockedPeer{}
			if blocked.Load() {
				if stale.Load() {
					b.Revision = newRev
				}
				rows = append(rows, b)
			}
			_ = json.NewEncoder(w).Encode(rows)
		case "POST /v1/peers/block":
			posts.Add(1)
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 2 || q["name"] != name || q["fingerprint"] != pin {
				t.Error("incorrect reviewed block payload")
			}
			blocked.Store(true)
			_ = json.NewEncoder(w).Encode(b)
		case "POST /v1/peers/unblock":
			posts.Add(1)
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 2 || q["fingerprint"] != pin {
				t.Error("incorrect reviewed unblock payload")
			}
			if stale.Load() && q["revision"] != newRev {
				http.Error(w, "changed", 409)
				return
			}
			if stale.Load() && q["revision"] == newRev {
				b.Revision = newRev
			} else if q["revision"] != rev {
				t.Error("wrong revision")
			}
			blocked.Store(false)
			_ = json.NewEncoder(w).Encode(map[string]any{"fingerprint": pin, "revision": b.Revision, "unblocked": true})
		default:
			t.Error("unexpected route: " + r.Method + " " + r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer h.Close()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, width: 45, height: 8, title: "Overview"}
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	exec := func(c tea.Cmd) {
		t.Helper()
		if c == nil {
			t.Fatal("missing command")
		}
		step(c())
	}
	no := func(msg tea.Msg) {
		t.Helper()
		if step(msg) != nil {
			t.Fatal("unexpected command")
		}
	}
	exec(step(key('T')))
	no(key('b'))
	if m.(screen).trust.phase != trustConfirmBlock || posts.Load() != 0 || strings.Contains(m.View(), "\x1b") {
		t.Fatal("unreviewed block or unsafe view")
	}
	no(key('y'))
	no(tea.KeyMsg{Type: tea.KeyEnter})
	if m.(screen).trust.phase != trustList {
		t.Fatal("Enter did not cancel block")
	}
	no(key('b'))
	no(tea.KeyMsg{Type: tea.KeyEsc})
	if m.(screen).trust.phase != trustList {
		t.Fatal("Esc did not cancel block")
	}
	no(key('b'))
	end := func() {
		t.Helper()
		for i := 0; i < 100 && !strings.Contains(m.View(), "y: confirm"); i++ {
			no(tea.KeyMsg{Type: tea.KeyRight})
		}
		if !strings.Contains(m.View(), "y: confirm") {
			t.Fatal("final review unavailable")
		}
	}
	end()
	no(tea.WindowSizeMsg{Width: 20, Height: 5})
	no(key('y'))
	no(tea.WindowSizeMsg{Width: 48, Height: 8})
	if m.(screen).trust.blockPage != 0 {
		t.Fatal("resize kept approval page")
	}
	no(key('y'))
	no(tea.WindowSizeMsg{Width: 100, Height: 30})
	if !strings.Contains(m.View(), pin) || !strings.Contains(m.View(), "Previously authorized") {
		t.Fatal("missing full identity/consequences")
	}
	end()
	for _, k := range []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune{'y'}, Paste: true}, {Type: tea.KeyRunes, Runes: []rune{'y'}, Alt: true}, {Type: tea.KeyRunes, Runes: []rune{'y', 'x'}}} {
		no(k)
	}
	c := step(key('y'))
	if c == nil {
		t.Fatal("literal approval missing")
	}
	no(key('y'))
	no(tea.KeyMsg{Type: tea.KeyEsc})
	exec(c)
	if posts.Load() != 1 || !strings.Contains(m.View(), "Exact identity blocked") {
		t.Fatal("block result not confirmed")
	}
	// Refresh is a read, never a retry. List parse and open review are also read-only.
	exec(step(key('B')))
	if posts.Load() != 1 || m.(screen).trust.phase != trustBlockedList {
		t.Fatal("blocked list unavailable or automatic retry")
	}
	no(tea.KeyMsg{Type: tea.KeyEnter})
	no(trustBlockedReply{id: -1, loading: true, notice: "stale response"})
	if !strings.Contains(m.View(), pin) || !strings.Contains(m.View(), rev) || !strings.Contains(m.View(), "Does not pair") {
		t.Fatal("unblock review omitted exact pin/revision")
	}
	no(key('n'))
	if m.(screen).trust.phase != trustBlockedList {
		t.Fatal("n did not cancel unblock")
	}
	no(tea.KeyMsg{Type: tea.KeyEnter})
	stale.Store(true)
	c = step(key('y'))
	exec(c)
	if posts.Load() != 2 || !blocked.Load() || !strings.Contains(m.View(), "Unblock not confirmed") {
		t.Fatal("stale unblock did not fail closed")
	}
	no(key('y'))
	exec(step(key('r')))
	if posts.Load() != 2 {
		t.Fatal("refresh retried mutation")
	}
	no(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), newRev) {
		t.Fatal("new revision not reviewed")
	}
	exec(step(key('y')))
	if posts.Load() != 3 || blocked.Load() || !strings.Contains(m.View(), "Not paired") {
		t.Fatal("unblock result not confirmed")
	}
	exec(step(key('r')))
	if posts.Load() != 3 || !strings.Contains(m.View(), "No blocked identities") {
		t.Fatal("unblock implicitly paired or retried")
	}
}
