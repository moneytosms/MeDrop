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

	"deviceshare/internal/clipboard"
	tea "github.com/charmbracelet/bubbletea"
)

func TestComposeExactPinnedTextAndClipboard(t *testing.T) {
	state := t.TempDir()
	pin := strings.Repeat("a", 64)
	peer := "desk\x1b[2J"
	payload := "hello\n<literal>\x1b[9m"
	var posts atomic.Int32
	var route atomic.Value
	route.Store("send")
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing token")
		}
		if r.Method == "GET" && r.URL.Path == "/v1/peers" {
			json.NewEncoder(w).Encode([]syncDraftPeer{{Name: peer, Pin: pin}})
			return
		}
		expected := route.Load().(string)
		if r.Method != "POST" || r.URL.Path != "/v1/"+expected {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
			return
		}
		posts.Add(1)
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["peer"] != peer || body["target_fingerprint"] != pin || body["text"] != payload {
			t.Error("wrong pinned payload")
		}
		if expected == "send" {
			if body["kind"] != "text" {
				t.Error("wrong kind")
			}
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(map[string]string{"id": "job", "peer": peer, "target_fingerprint": pin, "kind": "text", "status": "queued"})
			return
		}
		if body["format"] != "html" {
			t.Error("wrong format")
		}
		meta, _ := clipboard.Describe("html", payload)
		json.NewEncoder(w).Encode(struct {
			OfferID string    `json:"offer_id"`
			Expires time.Time `json:"expires"`
			clipboard.Metadata
		}{"offer", time.Now().Add(time.Minute), meta})
	}))
	defer h.Close()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, width: 80, height: 24, title: "Overview"}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	if step(key("M", true)) != nil {
		t.Fatal("pasted command opened compose")
	}
	for i, fmtKey := range []string{"1", "3"} {
		if i == 1 {
			route.Store("clipboard/offer")
		}
		load := step(key("M", false))
		if load == nil {
			t.Fatal("no compose mode")
		}
		step(load())
		if strings.Contains(m.View(), "\x1b") {
			t.Fatal("unsafe rendering")
		}
		step(tea.KeyMsg{Type: tea.KeyEnter})
		step(key(fmtKey, false))
		step(key(payload, true))
		step(tea.KeyMsg{Type: tea.KeyCtrlR})
		if strings.Contains(m.View(), "\x1b") || !strings.Contains(m.View(), pin) {
			t.Fatal("unsafe/incomplete review", m.View())
		}
		if step(key("y", true)) != nil || step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}, Alt: true}) != nil {
			t.Fatal("paste/Alt submitted")
		}
		step(tea.WindowSizeMsg{Width: 30, Height: 7})
		if step(key("y", false)) != nil {
			t.Fatal("blind submission")
		}
		step(tea.WindowSizeMsg{Width: 80, Height: 24})
		send := step(key("y", false))
		if send == nil || step(key("y", false)) != nil || posts.Load() != int32(i) {
			t.Fatal("not exactly one explicit submission")
		}
		step(send())
		if posts.Load() != int32(i+1) || strings.Contains(m.View(), payload) || (!strings.Contains(m.View(), "queued") && !strings.Contains(m.View(), "created")) {
			t.Fatal("bad result", m.View())
		}
		step(tea.KeyMsg{Type: tea.KeyEsc})
	}
}
func TestComposeInvalidURLAndCanceledLoad(t *testing.T) {
	var m tea.Model = screen{ctx: t.Context(), width: 80, height: 24, title: "Overview"}
	m, c := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	if c == nil {
		t.Fatal("missing load")
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m, _ = m.Update(composeReply{id: 1, phase: "loading", peers: []syncDraftPeer{{Name: "x", Pin: strings.Repeat("a", 64)}}})
	if m.(screen).mode == composeMode {
		t.Fatal("stale response reopened mode")
	}
	v := m.(screen)
	v.mode = composeMode
	v.compose = composeState{phase: "edit", format: "url", text: "javascript:alert(1)"}
	m, c = v.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	if c != nil || m.(screen).compose.phase != "edit" || !strings.Contains(m.View(), "HTTP or HTTPS") {
		t.Fatal("invalid URL accepted", m.View())
	}
}
