package tui

import (
	"context"
	"deviceshare/internal/discovery"
	tea "github.com/charmbracelet/bubbletea"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDiscoveryHintsNeverPairOrDial(t *testing.T) {
	var calls atomic.Int32
	var m tea.Model = screen{ctx: t.Context(), state: t.TempDir(), title: "Overview", width: 80, height: 24, discoveryBrowse: func(context.Context) ([]discovery.Candidate, error) {
		calls.Add(1)
		return []discovery.Candidate{{Name: "Safe Hint", Address: "10.1.2.3:1234"}, {Name: "Public", Address: "8.8.8.8:1234"}, {Name: "bad\x1b[2J", Address: "10.1.2.4:1234"}}, nil
	}}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	if step(key("B", true)) != nil {
		t.Fatal("paste started browse")
	}
	cmd := step(key("B", false))
	if cmd == nil || calls.Load() != 0 {
		t.Fatal("browse not explicit")
	}
	step(cmd())
	if calls.Load() != 1 || !strings.Contains(m.View(), "Safe Hint") || strings.Contains(m.View(), "Public") || strings.Contains(m.View(), "\x1b") {
		t.Fatal(m.View())
	}
	step(key("/", false))
	step(key("missing", true))
	step(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "No matching hints") {
		t.Fatal(m.View())
	}
	step(key("/", false))
	step(tea.KeyMsg{Type: tea.KeyEsc})
	step(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "No fingerprint was discovered") {
		t.Fatal(m.View())
	}
	step(tea.WindowSizeMsg{Width: 20, Height: 5})
	step(key("P", false))
	if m.(screen).mode != discoveryMode {
		t.Fatal("tiny view navigated")
	}
	step(tea.WindowSizeMsg{Width: 80, Height: 24})
	step(key("P", true))
	if m.(screen).mode != discoveryMode {
		t.Fatal("paste navigated")
	}
	if step(key("P", false)) != nil {
		t.Fatal("network request from hint")
	}
	v := m.(screen)
	if v.mode != "trust" || v.trust.phase != trustPin || v.trust.values[2] != "" || v.trust.values[1] != "10.1.2.3:1234" {
		t.Fatal("hint became trust or inferred fingerprint")
	}
}
