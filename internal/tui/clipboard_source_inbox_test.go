package tui

import (
	"deviceshare/internal/client"
	"deviceshare/internal/clipboard"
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

func TestSourceInboxTUIOptInExactReadClearPauseAndNoOSCopy(t *testing.T) {
	pin, gen := strings.Repeat("a", 64), strings.Repeat("b", 64)
	text := "hello\x1b[2J"
	meta, e := clipboard.Describe("text", text)
	if e != nil {
		t.Fatal(e)
	}
	received := time.Now().UTC()
	expires := received.Add(time.Minute)
	item := client.SourceInboxItem{Generation: gen, Received: received, Expires: expires, Metadata: meta}
	var enabled, has, stale atomic.Bool
	var writes, reads atomic.Int32
	status := func() client.SourceInboxStatus {
		on := enabled.Load()
		s := client.SourceInboxStatus{Enabled: &on, Runtime: "volatile_application_inbox"}
		if on {
			s.Peer, s.Fingerprint, s.Format = "peer", pin, "text"
			if has.Load() {
				copyItem := item
				if stale.Load() {
					copyItem.Generation = strings.Repeat("c", 64)
				}
				s.Current = &copyItem
			}
		}
		return s
	}
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "peer", Pin: pin}})
		case "POST /v1/clipboard/auto/receive-source":
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil {
				t.Error("bad payload")
			}
			switch q["action"] {
			case "status":
				if len(q) != 1 {
					t.Error("status accepted extra fields")
				}
			case "enable":
				writes.Add(1)
				if len(q) != 4 || q["peer"] != "peer" || q["fingerprint"] != pin || q["format"] != "text" {
					t.Error("bad opt-in")
				}
				enabled.Store(true)
			case "pause":
				writes.Add(1)
				if len(q) != 3 || q["peer"] != "peer" || q["fingerprint"] != pin {
					t.Error("bad pause")
				}
				enabled.Store(false)
				has.Store(false)
			case "read":
				reads.Add(1)
				if len(q) != 2 || q["generation"] != gen {
					t.Error("bad generation")
				}
				if stale.Load() {
					w.WriteHeader(409)
					return
				}
				json.NewEncoder(w).Encode(struct {
					State      string    `json:"state"`
					Generation string    `json:"generation"`
					Text       string    `json:"text"`
					Expires    time.Time `json:"expires"`
					clipboard.Metadata
				}{"received", gen, text, expires, meta})
				return
			case "clear":
				writes.Add(1)
				if len(q) != 2 || q["generation"] != gen {
					t.Error("bad clear generation")
				}
				if stale.Load() {
					w.WriteHeader(409)
					return
				}
				has.Store(false)
			default:
				t.Error("unexpected source operation")
			}
			json.NewEncoder(w).Encode(status())
		default:
			t.Error("unexpected route or OS fallback", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	state := t.TempDir()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e = os.WriteFile(filepath.Join(state, n), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, title: "Overview", width: 100, height: 28}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	run := func(cmd tea.Cmd) {
		t.Helper()
		if cmd == nil {
			t.Fatal("missing command", m.View())
		}
		step(cmd())
	}
	confirm := func() {
		t.Helper()
		if step(key("y", true)) != nil {
			t.Fatal("paste consent")
		}
		step(tea.WindowSizeMsg{Width: 45, Height: 12})
		if step(key("y", false)) != nil {
			t.Fatal("blind consent")
		}
		for i := 0; i < 50; i++ {
			step(tea.KeyMsg{Type: tea.KeyPgDown})
		}
		step(tea.WindowSizeMsg{Width: 35, Height: 8})
		if step(key("y", false)) != nil {
			t.Fatal("tiny consent")
		}
		step(tea.WindowSizeMsg{Width: 100, Height: 28})
		cmd := step(key("y", false))
		if cmd == nil || step(key("y", false)) != nil {
			t.Fatal("not a single attempt")
		}
		step(cmd())
	}
	if step(key("E", true)) != nil {
		t.Fatal("pasted shortcut")
	}
	run(step(key("E", false)))
	if writes.Load() != 0 || reads.Load() != 0 || !strings.Contains(m.View(), "Receive consent: off") {
		t.Fatal(m.View())
	}
	step(key("e", false))
	step(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), pin) || !strings.Contains(m.View(), "Future explicitly designated") {
		t.Fatal("missing consent review", m.View())
	}
	confirm()
	if writes.Load() != 1 || !strings.Contains(m.View(), "Receive consent enabled") {
		t.Fatal(m.View())
	}
	has.Store(true)
	run(step(key("r", false)))
	v := m.View()
	if strings.Contains(v, gen) || strings.Contains(v, text) || !strings.Contains(v, meta.Digest) || reads.Load() != 0 {
		t.Fatal("status exposed content or omitted metadata", v)
	}
	step(key("v", false))
	confirm()
	if reads.Load() != 1 || !strings.Contains(m.View(), `\x1b`) || strings.Contains(m.View(), "\x1b") || !strings.Contains(m.View(), "no OS clipboard write") {
		t.Fatal("unsafe preview or missing read result", m.View())
	}
	run(step(key("r", false)))
	step(key("c", false))
	stale.Store(true)
	confirm()
	if writes.Load() != 2 || !has.Load() || !strings.Contains(m.View(), "Action not confirmed") {
		t.Fatal("stale clear was treated as success")
	}
	stale.Store(false)
	run(step(key("r", false)))
	step(key("c", false))
	confirm()
	if writes.Load() != 3 || has.Load() || !strings.Contains(m.View(), "Checked volatile item cleared") {
		t.Fatal(m.View())
	}
	run(step(key("r", false)))
	step(key("p", false))
	confirm()
	if writes.Load() != 4 || enabled.Load() || !strings.Contains(m.View(), "Receive consent paused") {
		t.Fatal(m.View())
	}
}
