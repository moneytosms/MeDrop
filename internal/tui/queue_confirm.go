package tui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

const queueConfirmMode = "Confirm queue action"

type queueConfirmation struct {
	action string
	row    choice
}

func (m screen) confirmQueue(action string, row choice) screen {
	m.mode, m.title = queueConfirmMode, queueConfirmMode
	m.pendingQueue = queueConfirmation{action: action, row: row}
	return m
}

func (m screen) queueConfirmKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	pending := m.pendingQueue
	switch key.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "n":
		m.pendingQueue = queueConfirmation{}
		m.mode, m.title = "queue actions", "queue actions"
	case "y":
		m.pendingQueue = queueConfirmation{}
		if pending.row.Value == "" || pending.action != "cancel" && pending.action != "discard" {
			m.mode, m.title = "queue actions", "queue actions"
			return m, nil
		}
		return m.submit("queue", map[string]string{"id": pending.row.Value, "action": pending.action})
	}
	return m, nil
}

func (m screen) queueConfirmView() string {
	return strings.Join([]string{
		m.accent(m.fit("Device sharing / Confirm queue action")),
		m.fit("Action: " + m.pendingQueue.action),
		m.fit("Selected: " + strconv.QuoteToASCII(m.pendingQueue.row.Label)),
		m.fit("y Confirm"),
		m.fit("n / esc Back"),
		"",
	}, "\n")
}
