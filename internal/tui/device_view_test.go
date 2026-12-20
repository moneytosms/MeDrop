package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSelectedDeviceView(t *testing.T) {
	m := screen{title: "devices", mode: "devices", choices: []choice{{Label: "Desk", Value: "desk", Pin: strings.Repeat("a", 64)}}, width: 24, height: 12}
	selected, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	screen := selected.(screen)
	view := screen.View()
	if screen.target.Value != "desk" || !strings.Contains(view, "Desk") || strings.Contains(view, "\x1b") || strings.Contains(view, "Online") {
		t.Fatalf("unsafe or unclear selected view: %q", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if len(line) > 24 {
			t.Errorf("line overflow: %q", line)
		}
	}
	screen.width, screen.color = 80, true
	view = screen.View()
	if !strings.Contains(view, "reachability not checked") || !strings.Contains(view, "\x1b[1;34m") || !strings.Contains(view, "Inbox (all devices)") {
		t.Fatalf("missing device actions/status: %q", view)
	}
}
