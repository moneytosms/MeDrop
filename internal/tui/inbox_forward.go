package tui

import (
	"fmt"
	"strconv"
	"strings"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const inboxForwardPeerMode = "inbox forward peer"
const inboxForwardReviewMode = "inbox forward review"
const inboxForwardWorkingMode = "inbox forward working"

type inboxForwardDone struct {
	id         int
	transferID string
}

func (m screen) beginInboxForward(selected choice) (screen, tea.Cmd) {
	if selected.Receipt == nil {
		return m, nil
	}
	item := *selected.Receipt
	selected.Receipt = &item
	m.inboxTarget = selected
	m.target = choice{}
	return m.selectFrom(inboxForwardPeerMode)
}

func (m screen) inboxForwardKey(k tea.KeyMsg) (screen, tea.Cmd) {
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if k.Paste || m.mode == inboxForwardWorkingMode {
		return m, nil
	}
	if k.Type == tea.KeyEsc || k.String() == "n" {
		m.inboxTarget, m.target = choice{}, choice{}
		return m.selectFrom("inbox")
	}
	if m.mode == inboxForwardPeerMode {
		switch k.String() {
		case "j", "down":
			if m.page+1 < len(m.choices) {
				m.page++
			}
		case "k", "up":
			if m.page > 0 {
				m.page--
			}
		case "enter":
			if m.inboxTarget.Receipt == nil || m.page >= len(m.choices) {
				return m, nil
			}
			m.target = m.choices[m.page]
			if m.target.Pin == "" {
				return m, nil
			}
			m.mode = inboxForwardReviewMode
			m.request++
		}
		return m, nil
	}
	if !historyDeleteConfirmed(k) || !m.inboxForwardCanReview() || m.inboxTarget.Receipt == nil {
		return m, nil
	}
	item := *m.inboxTarget.Receipt
	peer := m.target
	m.inboxTarget, m.target = choice{}, choice{}
	m.mode = inboxForwardWorkingMode
	m.request++
	ctx, state, id := m.ctx, m.state, m.request
	return m, func() tea.Msg {
		transferID, _ := client.ForwardInbox(ctx, state, item.Key, item.Digest, peer.Value, peer.Pin)
		return inboxForwardDone{id: id, transferID: transferID}
	}
}

func (m screen) inboxForwardReviewLines() []string {
	if m.inboxTarget.Receipt == nil {
		return nil
	}
	item := m.inboxTarget.Receipt
	rows := []string{
		"Review inbox forward",
		"Name: " + strconv.QuoteToASCII(item.Name),
		"Received from: " + strconv.QuoteToASCII(item.Sender),
		fmt.Sprintf("Size: %d bytes", item.Size),
		"Transfer key: " + strconv.QuoteToASCII(item.Key),
		"Digest: " + strconv.QuoteToASCII(item.Digest),
		"Send to: " + strconv.QuoteToASCII(m.target.Value),
		"Fingerprint: " + strconv.QuoteToASCII(m.target.Pin),
		"Queue a verified copy; original remains. Delivery is separate.",
		"y Queue forward  n / esc Cancel",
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

func (m screen) inboxForwardCanReview() bool {
	return m.width >= 32 && m.height > len(m.inboxForwardReviewLines())
}

func (m screen) inboxForwardView() string {
	if m.mode == inboxForwardWorkingMode {
		return m.fit("Verifying and staging a copy…") + "\n"
	}
	if m.mode == inboxForwardReviewMode {
		if !m.inboxForwardCanReview() {
			return m.fit("Enlarge terminal to review.") + "\n" + m.fit("esc Cancel") + "\n"
		}
		return strings.Join(m.inboxForwardReviewLines(), "\n") + "\n"
	}
	var out strings.Builder
	line := func(s string) { fmt.Fprintln(&out, m.fit(s)) }
	line("Choose destination for inbox forward")
	if m.body != "" {
		line(m.body)
	}
	rows := 14
	if m.height > 0 {
		rows = min(rows, max(1, m.height-5))
	}
	base := m.page / rows * rows
	for i := base; i < len(m.choices) && i < base+rows; i++ {
		prefix := "  "
		if i == m.page {
			prefix = "> "
		}
		line(prefix + strconv.QuoteToASCII(m.choices[i].Label))
	}
	line("enter Review  j/k Navigate  esc Cancel")
	return out.String()
}
