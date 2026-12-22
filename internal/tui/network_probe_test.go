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

func TestNetworkProbeTUIOnlyExplicitPinnedRoutesAndStalePreflight(t *testing.T) {
	pin := strings.Repeat("a", 64)
	name := "peer\x1b[2J"
	ep1, ep2 := "127.0.0.1:3001", "[::1]:3002"
	var changed atomic.Bool
	var calls atomic.Int32
	now := time.Now().UTC()
	latency := int64(3)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/status":
			json.NewEncoder(w).Encode(client.NetworkPeer{Name: "local", Address: "127.0.0.1:3000", Fingerprint: pin})
		case "GET /v1/networks/outbound-policy":
			w.Write([]byte(`{"active":false,"allow_cidrs":[],"block_cidrs":[]}`))
		case "GET /v1/networks/reachability":
			w.Write([]byte("[]"))
		case "GET /v1/peers":
			ep := ep2
			if changed.Load() {
				ep = "[::1]:4000"
			}
			json.NewEncoder(w).Encode([]client.NetworkPeer{{Name: name, Address: ep1, Endpoints: []string{ep}, Fingerprint: pin}})
		case "POST /v1/networks/reachability":
			calls.Add(1)
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 2 || q["peer"] != name || q["target_fingerprint"] != pin {
				t.Error("lost exact pinned selection")
			}
			json.NewEncoder(w).Encode(client.PeerObservation{Peer: name, Fingerprint: pin, ObservedAt: now, LastSeen: &now, Status: "reachable", Routes: []client.RouteObservation{{Endpoint: ep1, Status: "reachable", ObservedAt: now, LatencyMS: &latency}, {Endpoint: ep2, Status: "offline", ObservedAt: now}}})
		default:
			t.Error("unexpected probe, discovery, or trust route", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	state := t.TempDir()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, title: "Overview", width: 100, height: 30}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	run := func(cmd tea.Cmd) {
		t.Helper()
		if cmd == nil {
			t.Fatal("missing action", m.View())
		}
		step(cmd())
	}
	run(step(key("n", false)))
	if calls.Load() != 0 || !strings.Contains(m.View(), "v Review paired probe") {
		t.Fatal("networks opened a probe or missing shortcut", m.View())
	}
	if step(key("v", true)) != nil {
		t.Fatal("pasted probe shortcut")
	}
	review := func() {
		t.Helper()
		run(step(key("v", false)))
		step(tea.KeyMsg{Type: tea.KeyEnter})
		v := m.View()
		if !strings.Contains(v, pin) || !strings.Contains(v, ep1) || !strings.Contains(v, ep2) || !strings.Contains(v, `\x1b`) || strings.Contains(v, "\x1b") {
			t.Fatal("unsafe/incomplete route review", v)
		}
		if step(key("y", true)) != nil {
			t.Fatal("pasted approval")
		}
		step(tea.WindowSizeMsg{Width: 45, Height: 12})
		if step(key("y", false)) != nil {
			t.Fatal("blind approval")
		}
		for i := 0; i < 60; i++ {
			step(tea.KeyMsg{Type: tea.KeyPgDown})
		}
		step(tea.WindowSizeMsg{Width: 35, Height: 8})
		if step(key("y", false)) != nil {
			t.Fatal("tiny approval")
		}
		step(tea.WindowSizeMsg{Width: 100, Height: 30})
	}
	review()
	changed.Store(true)
	cmd := step(key("y", false))
	if cmd == nil || step(key("y", false)) != nil {
		t.Fatal("not single attempt")
	}
	step(cmd())
	if calls.Load() != 0 || !strings.Contains(m.View(), "No probe attempted") {
		t.Fatal("stale preflight sent probe", m.View())
	}
	changed.Store(false)
	run(step(key("n", false)))
	review()
	run(step(key("y", false)))
	v := m.View()
	if calls.Load() != 1 || !strings.Contains(v, "Observed status:") || !strings.Contains(v, "reachable") || !strings.Contains(v, "Latency: 3 ms") || !strings.Contains(v, "offline") || strings.Contains(v, "\x1b") {
		t.Fatal("invalid observation view", v)
	}
	run(step(key("n", false)))
	if calls.Load() != 1 {
		t.Fatal("cache refresh repeated probe")
	}
	review()
	cmd = step(key("y", false))
	if cmd == nil {
		t.Fatal("missing reviewed probe")
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(m.View(), "Stopping the probe") {
		t.Fatal("cancel state missing")
	}
	step(cmd())
	if calls.Load() != 1 || !strings.Contains(m.View(), "No probe attempted") {
		t.Fatal("cancelled probe still attempted", m.View())
	}
	run(step(key("n", false)))
	if step(key("v", true)) != nil {
		t.Fatal("pasted action after cancel")
	}
	loading := step(key("v", false))
	if loading == nil {
		t.Fatal("no reload")
	}
	back := step(tea.KeyMsg{Type: tea.KeyEsc})
	if back == nil {
		t.Fatal("no cancel to networks")
	}
	step(back())
	step(loading())
	if m.(screen).title != networkTitle || calls.Load() != 1 {
		t.Fatal("stale selection response reactivated probe")
	}

}
