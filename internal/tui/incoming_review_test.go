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

func TestIncomingReviewPanelExactAndPolicy(t *testing.T) {
	pin := strings.Repeat("a", 64)
	id := strings.Repeat("b", 64)
	n := client.IncomingNotice{ID: id, Peer: "desk\x1b[0m", Fingerprint: pin, TransferKey: pin + "-" + strings.Repeat("c", 64) + "-0", Name: "a.txt", Kind: "file", Digest: strings.Repeat("d", 64), Size: 4, ConflictPolicy: "replace", State: "pending", Expires: time.Now().Add(time.Minute)}
	state := t.TempDir()
	var decisions, configPosts atomic.Int32
	var policy atomic.Bool
	policy.Store(true)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("bad auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/incoming":
			json.NewEncoder(w).Encode([]client.IncomingNotice{n})
		case "GET /v1/config":
			json.NewEncoder(w).Encode(map[string]any{"receiving": map[string]bool{"require_approval": policy.Load()}})
		case "POST /v1/incoming/decision":
			decisions.Add(1)
			var b map[string]string
			if json.NewDecoder(r.Body).Decode(&b) != nil || b["id"] != id || b["action"] != "approve" || len(b) != 2 {
				t.Error("wrong exact decision")
			}
			json.NewEncoder(w).Encode(map[string]string{"id": id, "state": "approved"})
		case "POST /v1/config":
			configPosts.Add(1)
			var b map[string]map[string]bool
			if json.NewDecoder(r.Body).Decode(&b) != nil || len(b) != 1 || len(b["receiving"]) != 1 || b["receiving"]["require_approval"] != false {
				t.Error("wrong policy patch")
			}
			policy.Store(false)
			json.NewEncoder(w).Encode(map[string]any{"receiving": map[string]bool{"require_approval": false}})
		default:
			t.Errorf("unexpected %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, width: 50, height: 12, title: "Overview"}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	if c := step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'N'}, Paste: true}); c != nil {
		t.Fatal("pasted shortcut")
	}
	c := step(key('N'))
	if c == nil {
		t.Fatal("panel unavailable")
	}
	step(c())
	if strings.Contains(m.View(), "\x1b") {
		t.Fatal("unsafe list")
	}
	if c = step(key('a')); c != nil {
		t.Fatal("unreviewed post")
	}
	if c = step(key('y')); c != nil {
		t.Fatal("first page approval")
	}
	all := ""
	for i := 0; i < 100; i++ {
		all += m.View()
		if strings.Contains(m.View(), "Confirm exact decision") {
			break
		}
		step(tea.KeyMsg{Type: tea.KeyRight})
	}
	if !strings.Contains(all, "configured") && !strings.Contains(strings.ToLower(all), "overwrite") {
		t.Fatal("overwrite warning missing")
	}
	if strings.Contains(all, "\x1b") || !strings.Contains(all, "Fingerprint:") {
		t.Fatal("unsafe review")
	}
	step(tea.WindowSizeMsg{Width: 20, Height: 6})
	if c = step(key('y')); c != nil {
		t.Fatal("blind tiny review")
	}
	step(tea.WindowSizeMsg{Width: 100, Height: 40})
	for i := 0; i < 100 && !strings.Contains(m.View(), "Confirm exact decision"); i++ {
		step(tea.KeyMsg{Type: tea.KeyRight})
	}
	if !strings.Contains(m.View(), pin) {
		t.Fatal("full fingerprint missing")
	}
	if c = step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}, Paste: true}); c != nil {
		t.Fatal("paste approval")
	}
	if c = step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}, Alt: true}); c != nil {
		t.Fatal("Alt approval")
	}
	c = step(key('y'))
	if c == nil || step(key('y')) != nil {
		t.Fatal("approval not exact once")
	}
	step(c())
	if decisions.Load() != 1 || !strings.Contains(m.View(), "Delivery is not confirmed") {
		t.Fatal("receipt incorrect")
	}
	c = step(key('r'))
	step(c())
	step(key('t'))
	if !strings.Contains(m.View(), "Turning default approval off") {
		t.Fatal("missing policy warning")
	}
	for i := 0; i < 100 && !strings.Contains(m.View(), "Confirm exact decision"); i++ {
		step(tea.KeyMsg{Type: tea.KeyRight})
	}
	c = step(key('y'))
	if c == nil {
		t.Fatal("missing confirmed policy save")
	}
	step(c())
	if configPosts.Load() != 1 || policy.Load() || !strings.Contains(m.View(), "policy saved") {
		t.Fatal("wrong policy receipt")
	}
}
func TestIncomingReviewIgnoresStaleLoadAndMalformedPolicy(t *testing.T) {
	m := screen{ctx: t.Context(), width: 80, height: 20, title: "Overview"}
	m, _ = m.openIncomingReview()
	old := m.request
	m, _ = m.incomingReviewKey(tea.KeyMsg{Type: tea.KeyEsc})
	m = m.onIncomingReview(incomingReviewReply{id: old, loading: true, ok: true})
	if m.mode == incomingReviewMode {
		t.Fatal("stale reply opened panel")
	}
	for _, s := range []string{`{}`, `{"receiving":{"require_approval":null}}`, `{"receiving":{"require_approval":"false"}}`} {
		if _, ok := readIncomingPolicy([]byte(s)); ok {
			t.Fatal("invalid policy accepted")
		}
	}
}
