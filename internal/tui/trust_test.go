package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestTrustPairExplicitConfirmation(t *testing.T) {
	state := t.TempDir()
	requests := make(chan map[string]any, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/peers" || r.Method != "POST" {
			http.Error(w, "wrong request", 400)
			return
		}
		var p map[string]any
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			http.Error(w, "bad json", 400)
			return
		}
		requests <- p
		w.Write([]byte("{}"))
	}))
	defer s.Close()
	for f, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "test"} {
		if err := os.WriteFile(filepath.Join(state, f), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: context.Background(), state: state, width: 80, height: 24}
	var cmd tea.Cmd
	key := func(k tea.KeyMsg) { m, cmd = m.Update(k) }
	runes := func(s string) { key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}) }
	enter := func() { key(tea.KeyMsg{Type: tea.KeyEnter}) }
	runes("P")
	for _, v := range []string{"peer", "127.0.0.1:1234", strings.Repeat("A", 64)} {
		runes(v)
		enter()
		if cmd != nil {
			t.Fatal("submitted before confirmation")
		}
	}
	if !strings.Contains(m.View(), "Compare the entire fingerprint") {
		t.Fatal(m.View())
	}
	enter()
	if cmd != nil {
		t.Fatal("Enter confirmed trust")
	}
	runes("y")
	if cmd == nil {
		t.Fatal("explicit confirmation did not submit")
	}
	cmd()
	select {
	case p := <-requests:
		if p["require_new"] != true || p["fingerprint"] != strings.Repeat("a", 64) || p["permissions"].(map[string]any)["files"] != false {
			t.Fatal(p)
		}
	default:
		t.Fatal("missing request")
	}
}

func TestTrustPermissionsAndRevokeRequireExplicitAction(t *testing.T) {
	p := trustPeer{Name: "bench", Fingerprint: strings.Repeat("a", 64)}
	m := screen{mode: "trust", width: 80, height: 24, trust: trustEditor{peers: []trustPeer{p}}}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil || !strings.Contains(next.View(), "Files: true") {
		t.Fatal(next.View())
	}
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("f")})
	if cmd != nil || !strings.Contains(next.View(), "Files: false") {
		t.Fatal(next.View())
	}
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if cmd != nil || !strings.Contains(next.View(), "Revoke") {
		t.Fatal(next.View())
	}
	_, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Fatal("Enter revoked trust")
	}
}
