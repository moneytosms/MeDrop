package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestDeviceSearchFiltersAndSelectionUsesVisibleRows(t *testing.T) {
	m := screen{mode: "devices", page: 1, choices: []choice{
		{Label: "Desktop", Value: "desktop", Pin: "abcd", Search: "10.0.0.1"},
		{Label: "Phone\x1b", Value: "phone", Pin: "ef01", Search: "[fd00::2]:9000"},
	}}
	press := func(key tea.KeyMsg) { model, _ := m.Update(key); m = model.(screen) }
	press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("FD00")})
	if m.page != 0 || len(m.visibleChoices()) != 1 || strings.Contains(m.View(), "\x1b") {
		t.Fatalf("unexpected search results: %q", m.View())
	}
	press(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != "devices" || m.deviceSearch || m.target.Value != "" {
		t.Fatal("applying a filter must not activate a device")
	}
	press(tea.KeyMsg{Type: tea.KeyEnter})
	if m.target.Value != "phone" || m.target.Pin != "ef01" {
		t.Fatalf("selected wrong identity: %#v", m.target)
	}
}

func TestDeviceSearchNoMatchClearsAndPreservesErrors(t *testing.T) {
	m := screen{mode: "devices", deviceQuery: "online", choices: []choice{{Label: "Desk", Value: "desk", Pin: "abcd"}}}
	if !strings.Contains(m.View(), "No devices match.") {
		t.Fatal(m.View())
	}
	m.deviceQuery = "ABCD"
	if len(m.visibleChoices()) != 1 {
		t.Fatal("fingerprint lookup is case-sensitive")
	}
	m.deviceQuery = "trusted"
	if len(m.visibleChoices()) != 1 {
		t.Fatal("trusted device was hidden")
	}
	model, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = model.(screen)
	if m.deviceQuery != "" || m.mode != "devices" || len(m.visibleChoices()) != 1 {
		t.Fatal("escape did not clear the filter")
	}
	m.choices, m.body = nil, "Daemon unavailable."
	m.deviceQuery = "desk"
	if !strings.Contains(m.View(), m.body) || strings.Contains(m.View(), "No devices match.") {
		t.Fatal(m.View())
	}
}
