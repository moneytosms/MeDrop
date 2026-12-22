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

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func TestIncomingPeerPolicyTUIExactReview(t *testing.T) {
	state := t.TempDir()
	pin := strings.Repeat("a", 64)
	rev := strings.Repeat("b", 64)
	newRev := strings.Repeat("c", 64)
	yes, no := true, false
	peer := "desk\x1b[0m"
	p := client.IncomingPeerPolicyRow{Peer: peer, Fingerprint: pin, Mode: "inherit", RequireApproval: &yes}
	v := client.IncomingPolicyView{Revision: rev, DefaultRequireApproval: &yes, Peers: []client.IncomingPeerPolicyRow{p}}
	var posts atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/incoming":
			w.Write([]byte("[]"))
		case "GET /v1/config":
			w.Write([]byte(`{"receiving":{"require_approval":true}}`))
		case "GET /v1/incoming/policy":
			json.NewEncoder(w).Encode(v)
		case "POST /v1/incoming/policy":
			posts.Add(1)
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 5 || q["peer"] != peer || q["fingerprint"] != pin || q["revision"] != rev || q["expected_mode"] != "inherit" || q["mode"] != "automatic" {
				t.Error("wrong policy patch")
			}
			json.NewEncoder(w).Encode(struct {
				Revision string `json:"revision"`
				client.IncomingPeerPolicyRow
			}{newRev, client.IncomingPeerPolicyRow{Peer: peer, Fingerprint: pin, Mode: "automatic", RequireApproval: &no}})
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for k, val := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, k), []byte(val), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, width: 60, height: 10, title: "Overview"}
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	c := step(key('N'))
	step(c())
	c = step(key('p'))
	if c == nil {
		t.Fatal("peer policy mode unavailable")
	}
	step(c())
	if strings.Contains(m.View(), "\x1b") {
		t.Fatal("unsafe peer policy display")
	}
	step(key('a'))
	if c = step(key('y')); c != nil {
		t.Fatal("blind first page confirmation")
	}
	for i := 0; i < 100 && !strings.Contains(m.View(), "Save exact policy"); i++ {
		step(tea.KeyMsg{Type: tea.KeyRight})
	}
	step(tea.WindowSizeMsg{Width: 20, Height: 5})
	if c = step(key('y')); c != nil {
		t.Fatal("tiny approval")
	}
	step(tea.WindowSizeMsg{Width: 100, Height: 40})
	for i := 0; i < 100 && !strings.Contains(m.View(), "Save exact policy"); i++ {
		step(tea.KeyMsg{Type: tea.KeyRight})
	}
	if !strings.Contains(m.View(), pin) || !strings.Contains(m.View(), "automatically") {
		t.Fatal("incomplete peer policy review")
	}
	if c = step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}, Paste: true}); c != nil {
		t.Fatal("paste approved")
	}
	c = step(key('y'))
	if c == nil || step(key('y')) != nil {
		t.Fatal("submission not exact once")
	}
	step(c())
	if posts.Load() != 1 || !strings.Contains(m.View(), "policy saved") {
		t.Fatal("invalid policy result")
	}
}
