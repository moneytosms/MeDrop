package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestReviewedCreateRequiresFullVisibleReview(t *testing.T) {
	m := syncCreateConfirmation{prompt: strings.Repeat(strings.Repeat("a", 64)+"\n", 6)}
	y := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}
	update := func(v tea.Msg) tea.Cmd {
		t.Helper()
		next, cmd := m.Update(v)
		m = next.(syncCreateConfirmation)
		return cmd
	}
	if update(y) != nil || m.yes {
		t.Fatal("confirmed before terminal size known")
	}
	update(tea.WindowSizeMsg{Width: 20, Height: 7})
	if update(y) != nil || m.yes || !strings.Contains(m.View(), "Enlarge") {
		t.Fatal("confirmed at unusable dimensions")
	}
	update(tea.WindowSizeMsg{Width: 34, Height: 9})
	if update(y) != nil || m.yes {
		t.Fatal("confirmed before all pages were reviewed")
	}
	pages, _ := m.pages()
	for range len(pages) - 1 {
		update(tea.KeyMsg{Type: tea.KeyRight})
	}
	paste := y
	paste.Paste = true
	if update(paste) != nil || m.yes {
		t.Fatal("paste confirmed creation")
	}
	update(tea.WindowSizeMsg{Width: 40, Height: 10})
	if update(y) != nil || m.yes || m.page != 0 {
		t.Fatal("terminal resize did not reset approval")
	}
	pages, _ = m.pages()
	for range len(pages) - 1 {
		update(tea.KeyMsg{Type: tea.KeyRight})
	}
	if update(y) == nil || !m.yes {
		t.Fatal("explicit confirmation after full review not honored")
	}
}
