package tui

import (
	"deviceshare/internal/client"
	"deviceshare/internal/peerinfo"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestNetworkDeviceInfoTUIExplicitExactAndStale(t *testing.T) {
	pin := strings.Repeat("a", 64)
	name := "peer\x1b[2J"
	var changed, changeAfter atomic.Bool
	var posts atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/status":
			_ = json.NewEncoder(w).Encode(client.NetworkPeer{Name: "local", Address: "127.0.0.1:1", Fingerprint: pin})
		case "GET /v1/networks/outbound-policy":
			_, _ = w.Write([]byte(`{"active":false,"allow_cidrs":[],"block_cidrs":[]}`))
		case "GET /v1/networks/reachability":
			_, _ = w.Write([]byte("[]"))
		case "GET /v1/peers":
			ep := "127.0.0.1:2"
			if changed.Load() {
				ep = "127.0.0.1:3"
			}
			_ = json.NewEncoder(w).Encode([]client.NetworkPeer{{Name: name, Fingerprint: pin, Address: ep}})
		case "POST /v1/networks/device-info":
			posts.Add(1)
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 2 || q["peer"] != name || q["target_fingerprint"] != pin {
				t.Error("not exact pinned request")
			}
			if changeAfter.Load() {
				changed.Store(true)
			}
			_ = json.NewEncoder(w).Encode(peerinfo.Observation{Peer: name, Fingerprint: pin, ObservedAt: time.Now(), SelfReported: true, Info: peerinfo.Local()})
		default:
			t.Error("unexpected network/trust route", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer h.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, width: 100, height: 30, title: "Overview"}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	run := func(c tea.Cmd) {
		t.Helper()
		if c == nil {
			t.Fatal("missing command")
		}
		step(c())
	}
	run(step(key('n')))
	if posts.Load() != 0 {
		t.Fatal("opening Networks probed device info")
	}
	review := func() {
		t.Helper()
		run(step(key('v')))
		if !strings.Contains(m.View(), "i Review self-reported device info") {
			t.Fatal("info selection unavailable")
		}
		if c := step(key('i')); c != nil {
			t.Fatal("selection sent probe")
		}
		if !strings.Contains(m.View(), pin) || !strings.Contains(m.View(), "self-reported") || strings.Contains(m.View(), "\x1b") {
			t.Fatal("unsafe identity review")
		}
	}
	review()
	if c := step(tea.KeyMsg{Type: tea.KeyEnter}); c != nil || m.(screen).networkProbe.phase != "select" {
		t.Fatal("Enter confirmed")
	}
	step(key('i'))
	step(tea.WindowSizeMsg{Width: 45, Height: 12})
	if step(key('y')) != nil {
		t.Fatal("early review approved")
	}
	for i := 0; i < 50; i++ {
		step(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	step(tea.WindowSizeMsg{Width: 35, Height: 8})
	if step(key('y')) != nil {
		t.Fatal("tiny approval")
	}
	step(tea.WindowSizeMsg{Width: 100, Height: 30})
	if m.(screen).networkProbe.offset != 0 {
		t.Fatal("resize did not reset")
	}
	for _, k := range []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune{'y'}, Paste: true}, {Type: tea.KeyRunes, Runes: []rune{'y'}, Alt: true}, {Type: tea.KeyRunes, Runes: []rune{'y', 'x'}}} {
		if step(k) != nil {
			t.Fatal("modified approval")
		}
	}
	changed.Store(true)
	run(step(key('y')))
	if posts.Load() != 0 || !strings.Contains(m.View(), "No probe attempted") {
		t.Fatal("stale preflight probed")
	}
	changed.Store(false)
	run(step(key('n')))
	review()
	changeAfter.Store(true)
	run(step(key('y')))
	if posts.Load() != 1 || !strings.Contains(m.View(), "Device info not shown") || strings.Contains(m.View(), "Advertised protocol capabilities") {
		t.Fatal("stale result rendered")
	}
	changed.Store(false)
	changeAfter.Store(false)
	run(step(key('n')))
	review()
	c := step(key('y'))
	if c == nil || step(key('y')) != nil {
		t.Fatal("probe not single attempt")
	}
	// Completed response may be waiting for Update when the user cancels.
	msg := c()
	step(tea.KeyMsg{Type: tea.KeyEsc})
	step(msg)
	if posts.Load() != 2 || !strings.Contains(m.View(), "cancelled") || strings.Contains(m.View(), "Advertised protocol capabilities") {
		t.Fatal("cancelled result rendered")
	}
	run(step(key('n')))
	review()
	run(step(key('y')))
	v := m.View()
	if posts.Load() != 3 || !strings.Contains(v, pin) || !strings.Contains(v, "Self-reported operating system:") || !strings.Contains(v, "Advertised protocol capabilities") || !strings.Contains(v, "device-info-v1") || strings.Contains(v, "\x1b") {
		t.Fatal("invalid metadata presentation", v)
	}
	run(step(key('n')))
	if posts.Load() != 3 {
		t.Fatal("network refresh repeated metadata request")
	}
}
