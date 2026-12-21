package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	createReceiptConfirmed = "The recipient previously confirmed creation.\nThis does not check whether the file still exists."
	createReceiptUnknown   = "Result unknown.\nThis does not mean the file is absent."
)

func (m screen) createReceiptKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.syncDraft
	if !k.Paste {
		switch k.Type {
		case tea.KeyCtrlC, tea.KeyEsc:
			if d.receiptCancel != nil {
				d.receiptCancel()
			}
			d.receiptID = ""
			if k.Type == tea.KeyCtrlC {
				m.request++
				return m, tea.Quit
			}
			return m.loadSyncReview()
		}
	}
	switch d.phase {
	case "choose":
		if k.Paste {
			return m, nil
		}
		switch k.String() {
		case "j", "down":
			d.index = min(d.index+1, len(d.peers)-1)
		case "k", "up":
			d.index = max(0, d.index-1)
		case "enter":
			if d.index >= 0 && d.index < len(d.peers) {
				d.phase = "receipt-id"
			}
		}
	case "receipt-id":
		switch k.Type {
		case tea.KeyBackspace, tea.KeyCtrlH:
			if !k.Paste && len(d.receiptID) > 0 {
				d.receiptID = d.receiptID[:len(d.receiptID)-1]
			}
		case tea.KeyCtrlU:
			if !k.Paste {
				d.receiptID = ""
			}
		case tea.KeyRunes:
			add := string(k.Runes)
			if len(d.receiptID)+len(add) <= 32 && !strings.ContainsFunc(add, func(c rune) bool {
				return !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f')
			}) {
				d.receiptID += add
			}
		case tea.KeyEnter:
			if !k.Paste && len(d.receiptID) == 32 {
				d.phase = "receipt-review"
			}
		}
	case "receipt-review":
		if k.Paste || k.Type != tea.KeyRunes || len(k.Runes) != 1 {
			return m, nil
		}
		if k.Runes[0] == 'n' {
			d.phase = "receipt-id"
		} else if k.Runes[0] == 'y' {
			if _, fits := m.createReceiptReview(); !fits {
				return m, nil
			}
			p, receipt := d.peers[d.index], d.receiptID
			ctx, cancel := context.WithCancel(m.ctx)
			m.request++
			id, state := m.request, m.state
			d.phase, d.receiptCancel = "working", cancel
			return m, func() tea.Msg {
				defer cancel()
				result, err := client.LookupSyncCreateResult(ctx, state, p.Name, p.Pin, receipt)
				notice := createReceiptUnknown
				if err == nil && result == client.SyncCreateConfirmedCreated {
					notice = createReceiptConfirmed
				}
				return syncDraftResult{id: id, notice: notice}
			}
		}
	}
	return m, nil
}

func (m screen) wrapCreateReceipt(lines ...string) []string {
	width := max(1, m.width-1)
	var out []string
	for _, line := range lines {
		for len(line) > width {
			out = append(out, line[:width])
			line = line[width:]
		}
		out = append(out, line)
	}
	return out
}

func (m screen) createReceiptReview() ([]string, bool) {
	d := m.syncDraft
	if m.width < 32 || m.height < 8 || len(d.receiptID) != 32 || d.index < 0 || d.index >= len(d.peers) {
		return nil, false
	}
	p := d.peers[d.index]
	lines := m.wrapCreateReceipt("Recipient: "+strconv.QuoteToASCII(p.Name), "Fingerprint: "+p.Pin,
		"Result ID: "+d.receiptID, "Read-only historical lookup; sends no files.")
	return lines, len(lines)+3 <= m.height
}

func (m screen) createReceiptView() string {
	d := m.syncDraft
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line("Check create result")
	switch d.phase {
	case "loading":
		line("Reading paired devices...")
	case "choose":
		if d.index >= 0 && d.index < len(d.peers) {
			line("Recipient: " + strconv.QuoteToASCII(d.peers[d.index].Name))
			line("j/k Choose  Enter Select")
		}
	case "receipt-id":
		for _, s := range m.wrapCreateReceipt("Enter a 32-digit lowercase hex Result ID:", d.receiptID) {
			line(s)
		}
		line("Enter Review  Ctrl+U Clear")
	case "receipt-review":
		if details, fits := m.createReceiptReview(); fits {
			for _, s := range details {
				line(s)
			}
			line("y Check  n Edit")
		} else {
			line("Enlarge terminal to review.")
		}
	case "working":
		line("Checking the recipient...")
	case "result":
		for _, s := range m.wrapCreateReceipt(strings.Split(d.notice, "\n")...) {
			line(s)
		}
	}
	line("esc Back")
	return b.String()
}
