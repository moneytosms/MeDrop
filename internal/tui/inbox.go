package tui

import (
	"fmt"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func (m screen) inboxSaveKey(key tea.KeyMsg) (screen, tea.Cmd) {
	switch key.Type {
	case tea.KeyCtrlC:
		return m, tea.Quit
	case tea.KeyEsc:
		m.inboxTarget, m.inboxDestination = choice{}, ""
		return m.selectFrom("inbox")
	case tea.KeyCtrlU:
		m.inboxDestination = ""
	case tea.KeyBackspace:
		_, width := utf8.DecodeLastRuneInString(m.inboxDestination)
		m.inboxDestination = m.inboxDestination[:len(m.inboxDestination)-width]
	case tea.KeyEnter:
		if m.inboxDestination == "" || m.inboxTarget.Receipt == nil {
			return m, nil
		}
		selected, destination := *m.inboxTarget.Receipt, m.inboxDestination
		m.inboxTarget, m.inboxDestination = choice{}, ""
		m.mode, m.choices, m.page = "", nil, 0
		m.body = "Verifying and saving a copy…"
		m.request++
		id := m.request
		return m, func() tea.Msg {
			target, _, err := client.SaveInbox(m.ctx, m.state, selected.Key, destination, &selected)
			if err != nil {
				return reply{"Save inbox copy", fmt.Sprintf("%q", err.Error()), id}
			}
			return reply{"Save inbox copy", fmt.Sprintf("Saved to %q", target), id}
		}
	case tea.KeyRunes, tea.KeySpace:
		runes := key.Runes
		if key.Type == tea.KeySpace && len(runes) == 0 {
			runes = []rune{' '}
		}
		for _, r := range runes {
			if !unicode.IsControl(r) && len(m.inboxDestination)+utf8.RuneLen(r) <= 4096 {
				m.inboxDestination += string(r)
			}
		}
	}
	return m, nil
}
