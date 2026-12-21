package tui

import (
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
)

func (m screen) visibleChoices() []choice {
	query := strings.ToLower(strings.TrimSpace(m.deviceQuery))
	if m.mode != "devices" || query == "" {
		return m.choices
	}
	var rows []choice
	for _, row := range m.choices {
		if strings.Contains(strings.ToLower(row.Label), query) ||
			strings.Contains(strings.ToLower(row.Pin), query) ||
			strings.Contains(strings.ToLower(row.Search), query) || query == "trusted" {
			rows = append(rows, row)
		}
	}
	return rows
}

func (m screen) searchDeviceKey(key tea.KeyMsg) screen {
	switch key.Type {
	case tea.KeyEnter:
		m.deviceSearch = false
	case tea.KeyEsc:
		m.deviceQuery, m.page, m.deviceSearch = "", 0, false
	case tea.KeyBackspace, tea.KeyCtrlH:
		rs := []rune(m.deviceQuery)
		if len(rs) > 0 {
			m.deviceQuery, m.page = string(rs[:len(rs)-1]), 0
		}
	case tea.KeySpace, tea.KeyRunes:
		rs := []rune(m.deviceQuery)
		input := key.Runes
		if key.Type == tea.KeySpace {
			input = []rune{' '}
		}
		for _, r := range input {
			if len(rs) >= 96 {
				break
			}
			if unicode.IsPrint(r) {
				rs = append(rs, r)
			}
		}
		m.deviceQuery, m.page = string(rs), 0
	}
	return m
}
