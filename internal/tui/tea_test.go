package tui

import (
	"bytes"
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestKeyNavigation(t *testing.T) {
	m := screen{ctx: context.Background(), title: "Overview"}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	if cmd == nil || !strings.Contains(next.View(), "devices") {
		t.Fatal("peers not requested")
	}
	next, _ = next.Update(reply{title: "stale", body: "old", id: 0})
	if strings.Contains(next.View(), "stale") {
		t.Fatal("applied stale reply")
	}
	next, _ = next.Update(selection{id: 1, mode: "devices", choices: []choice{{Label: "one"}, {Label: "two"}}})
	next, _ = next.Update(tea.KeyMsg{Type: tea.KeyDown})
	if strings.Contains(next.View(), `> "one"`) || !strings.Contains(next.View(), `> "two"`) {
		t.Fatal("did not scroll")
	}
}
func TestLineModeExit(t *testing.T) {
	var out bytes.Buffer
	if e := Run(context.Background(), t.TempDir(), strings.NewReader("x\n"), &out); e != nil || !strings.Contains(out.String(), "x exit") {
		t.Fatalf("bad exit: %v", e)
	}
}
