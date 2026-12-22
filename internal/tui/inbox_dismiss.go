package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const inboxDismissMode = "inbox dismiss"
const inboxDismissWorking = "inbox dismiss working"

type inboxDismissDone struct {
	id        int
	confirmed bool
}

func (m screen) beginInboxDismiss(selected choice) (screen, tea.Cmd) {
	if selected.Receipt == nil {
		return m, nil
	}
	// Copy the exact displayed receipt: a later inbox refresh cannot retarget it.
	item := *selected.Receipt
	selected.Receipt = &item
	m.inboxTarget = selected
	m.mode = inboxDismissMode
	m.request++
	return m, nil
}

func (m screen) inboxDismissKey(k tea.KeyMsg) (screen, tea.Cmd) {
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if k.Paste || k.Alt || m.mode == inboxDismissWorking {
		return m, nil
	}
	if k.Type == tea.KeyEsc || k.String() == "n" {
		m.inboxTarget = choice{}
		return m.selectFrom("inbox")
	}
	if !historyDeleteConfirmed(k) || m.inboxTarget.Receipt == nil || !m.inboxDismissCanReview() {
		return m, nil
	}
	item := *m.inboxTarget.Receipt
	m.inboxTarget = choice{}
	m.mode = inboxDismissWorking
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		attempt, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		err := client.DismissInbox(attempt, state, item.Key, item.Digest)
		return inboxDismissDone{id: id, confirmed: err == nil}
	}
}

func (m screen) inboxDismissDetails() []string {
	if m.inboxTarget.Receipt == nil {
		return nil
	}
	item := m.inboxTarget.Receipt
	rows := []string{
		"Review inbox dismissal",
		"Name: " + strconv.QuoteToASCII(item.Name),
		"Sender: " + strconv.QuoteToASCII(item.Sender),
		fmt.Sprintf("Size: %d bytes", item.Size),
		"Transfer key: " + strconv.QuoteToASCII(item.Key),
		"Digest: " + strconv.QuoteToASCII(item.Digest),
		"Hide this record; retain saved bytes and transfer receipt.",
		"y Dismiss  n / esc Cancel",
	}
	width := max(1, m.width-1)
	var lines []string
	for _, row := range rows {
		for len(row) > width {
			lines = append(lines, row[:width])
			row = row[width:]
		}
		lines = append(lines, row)
	}
	return lines
}

func (m screen) inboxDismissCanReview() bool {
	return m.width >= 32 && m.height > len(m.inboxDismissDetails())
}

func (m screen) inboxDismissView() string {
	if m.mode == inboxDismissWorking {
		return m.fit("Confirming inbox dismissal…") + "\n"
	}
	if !m.inboxDismissCanReview() {
		return m.fit("Enlarge terminal to review.") + "\n" + m.fit("esc Cancel") + "\n"
	}
	return strings.Join(m.inboxDismissDetails(), "\n") + "\n"
}
