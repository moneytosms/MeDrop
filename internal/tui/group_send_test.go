package tui

import (
	"encoding/json"
	tea "github.com/charmbracelet/bubbletea"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGroupSendReviewPagesExactPinsAndPartialReceipt(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	state := t.TempDir()
	source := filepath.Join(t.TempDir(), "file.txt")
	if e := os.WriteFile(source, []byte("file"), 0600); e != nil {
		t.Fatal(e)
	}
	var writes, resolve atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "first", Pin: a}, {Name: "second", Pin: b}, {Name: "third", Pin: c}})
		case "GET /v1/peer-book":
			if r.URL.Query().Get("resolve") == "team" {
				resolve.Add(1)
				json.NewEncoder(w).Encode([]map[string]string{{"name": "first", "fingerprint": a}, {"name": "second", "fingerprint": b}, {"name": "third", "fingerprint": c}})
			} else {
				json.NewEncoder(w).Encode(bookView{Favorites: []string{}, Groups: map[string][]string{"team": {"first", "second", "third"}}})
			}
		case "POST /v1/send":
			n := writes.Add(1)
			var q struct {
				Peer   string
				Pin    string `json:"target_fingerprint"`
				Paths  []string
				Review struct {
					Group   string
					Members map[string]string
				} `json:"group_review"`
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Review.Group != "team" || q.Review.Members["first"] != a || q.Review.Members["second"] != b || q.Review.Members["third"] != c || len(q.Paths) != 1 || q.Paths[0] != source {
				t.Error("lost exact review")
			}
			if n == 1 && q.Peer == "first" && q.Pin == a {
				w.WriteHeader(202)
				json.NewEncoder(w).Encode(map[string]string{"id": strings.Repeat("d", 64), "peer": "first", "target_fingerprint": a, "kind": "file", "status": "queued"})
			} else if n == 2 && q.Peer == "second" && q.Pin == b {
				http.Error(w, "sensitive daemon detail", 409)
			} else {
				t.Error("unexpected attempt")
				w.WriteHeader(400)
			}
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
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
	load := step(key("G", false))
	step(load())
	step(key("g", false))
	choose := step(key("s", false))
	if choose == nil {
		t.Fatal("no group review")
	}
	step(choose())
	step(key(source, true))
	step(tea.KeyMsg{Type: tea.KeyEnter})
	v := m.View()
	if !strings.Contains(v, a) || !strings.Contains(v, b) || !strings.Contains(v, c) || !strings.Contains(strings.ReplaceAll(v, "\n", ""), strconv.QuoteToASCII(source)) || !strings.Contains(v, "not a frozen snapshot") || writes.Load() != 0 {
		t.Fatal("review missing identity or source", v)
	}
	if step(key("y", true)) != nil {
		t.Fatal("pasted approval")
	}
	step(tea.WindowSizeMsg{Width: 50, Height: 12})
	if step(key("y", false)) != nil {
		t.Fatal("unseen recipients approved")
	}
	for i := 0; i < 40; i++ {
		step(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	step(tea.WindowSizeMsg{Width: 40, Height: 8})
	if step(key("y", false)) != nil {
		t.Fatal("tiny review approved")
	}
	step(tea.WindowSizeMsg{Width: 100, Height: 28})
	cmd := step(key("y", false))
	if cmd == nil || step(key("y", false)) != nil || writes.Load() != 0 {
		t.Fatal("not exact single queue command")
	}
	step(cmd())
	v = m.View()
	if writes.Load() != 2 || resolve.Load() != 2 || !strings.Contains(v, "Confirmed queued 1; unconfirmed 1; not attempted 1") || !strings.Contains(v, "may have queued") || !strings.Contains(v, strings.Repeat("d", 64)) || strings.Contains(v, "sensitive daemon detail") {
		t.Fatal("incorrect partial result", v)
	}
}

func TestAdHocSendNoImplicitRecipientsAndPartialReceipt(t *testing.T) {
	a, b, c, d := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	state := t.TempDir()
	source := filepath.Join(t.TempDir(), "file.txt")
	if e := os.WriteFile(source, []byte("file"), 0600); e != nil {
		t.Fatal(e)
	}
	var writes atomic.Int32
	var stale atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			pin := c
			if stale.Load() {
				pin = d
			}
			json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "first", Pin: a}, {Name: "omitted", Pin: b}, {Name: "third", Pin: pin}, {Name: "last", Pin: d}})
		case "POST /v1/send":
			var q struct {
				Peer   string
				Pin    string `json:"target_fingerprint"`
				Review struct {
					AdHoc   bool `json:"ad_hoc"`
					Group   string
					Members map[string]string
				} `json:"group_review"`
				Paths []string
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil || !q.Review.AdHoc || q.Review.Group != "" || len(q.Review.Members) != 2 || q.Review.Members["first"] != a || q.Review.Members["third"] != c || len(q.Paths) != 1 || q.Paths[0] != source {
				t.Error("wrong selected guard", q)
			}
			n := writes.Add(1)
			if n == 1 && q.Peer == "first" && q.Pin == a {
				w.WriteHeader(202)
				json.NewEncoder(w).Encode(map[string]string{"id": d, "peer": "first", "target_fingerprint": a, "kind": "file", "status": "queued"})
			} else if n == 2 && q.Peer == "third" && q.Pin == c {
				http.Error(w, "private details", 409)
			} else {
				t.Error("unexpected send", q)
				w.WriteHeader(400)
			}
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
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
	space := tea.KeyMsg{Type: tea.KeySpace}
	start := func() {
		t.Helper()
		cmd := step(key("V", false))
		if cmd == nil {
			t.Fatal("no selection")
		}
		step(cmd())
		step(enter)
		if !strings.Contains(m.View(), "Select at least two") {
			t.Fatal("empty selection accepted", m.View())
		}
		step(key(" ", true))
		step(enter)
		if !strings.Contains(m.View(), "Selected 0") {
			t.Fatal("pasted selection accepted")
		}
		step(space)
		step(key("j", false))
		step(key("j", false))
		step(key("j", false))
		step(space)
		step(enter)
		step(key(source, true))
		step(enter)
		v := m.View()
		if !strings.Contains(v, a) || !strings.Contains(v, c) || strings.Contains(v, b) || strings.Contains(v, "omitted") || !strings.Contains(v, "not a saved group") {
			t.Fatal("wrong review", v)
		}
		if step(key("y", true)) != nil {
			t.Fatal("paste approved")
		}
		step(tea.WindowSizeMsg{Width: 45, Height: 12})
		if step(key("y", false)) != nil {
			t.Fatal("unseen review approved")
		}
		for i := 0; i < 40; i++ {
			step(tea.KeyMsg{Type: tea.KeyPgDown})
		}
		if step(key("y", true)) != nil {
			t.Fatal("paste approved")
		}
	}
	start()
	cmd := step(key("y", false))
	if cmd == nil || step(key("y", false)) != nil {
		t.Fatal("not single reviewed command")
	}
	step(cmd())
	step(tea.WindowSizeMsg{Width: 100, Height: 28})
	if writes.Load() != 2 || !strings.Contains(m.View(), "Confirmed queued 1; unconfirmed 1; not attempted 0") {
		t.Fatal("bad partial receipt", m.View())
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	start()
	stale.Store(true)
	cmd = step(key("y", false))
	if cmd == nil {
		t.Fatal("no preflight")
	}
	step(cmd())
	step(tea.WindowSizeMsg{Width: 100, Height: 28})
	if writes.Load() != 2 || !strings.Contains(m.View(), "Selected identities changed") {
		t.Fatal("stale send", m.View())
	}
}
