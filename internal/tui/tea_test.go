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
	if e := Run(context.Background(), t.TempDir(), strings.NewReader("x\n"), &out); e != nil || !strings.Contains(out.String(), "x exit") || !strings.HasPrefix(out.String(), "MeDrop  |  ") {
		t.Fatalf("bad exit: %v", e)
	}
}

func TestMeDropDisplayHeadings(t *testing.T) {
	tests := []struct {
		name string
		view screen
		want string
	}{
		{"overview", screen{title: "Overview", width: 80}, "MeDrop  /  Overview"},
		{"devices", screen{mode: "devices", title: "devices", width: 80}, "MeDrop  /  devices"},
		{"generic", screen{title: "status", width: 80}, "MeDrop  /  status"},
		{"trust", screen{mode: "trust", trust: trustEditor{phase: trustList}, width: 80}, "MeDrop · Trusted peers"},
		{"queue confirmation", screen{mode: queueConfirmMode, width: 80}, "MeDrop / Confirm queue action"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.view.View(); !strings.HasPrefix(got, tc.want) {
				t.Fatalf("view %q does not start with %q", got, tc.want)
			}
		})
	}
}
