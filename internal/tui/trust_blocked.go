package tui

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

type trustBlockedReply struct {
	id      int
	loading bool
	rows    []client.BlockedPeer
	notice  string
}

func (m screen) openBlockedTrust() (screen, tea.Cmd) {
	m.request++
	m.page = 0
	m.trust.phase = trustBlockedLoading
	m.trust.blocked = nil
	m.trust.blockedTarget = client.BlockedPeer{}
	m.trust.err = ""
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		rows, err := client.ListBlockedPeers(c, state)
		if err != nil {
			return trustBlockedReply{id: id, loading: true, notice: "Blocked identity list unavailable. Refresh before retrying."}
		}
		return trustBlockedReply{id: id, loading: true, rows: rows}
	}
}

func (m screen) onBlockedTrustReply(r trustBlockedReply) screen {
	if m.mode != "trust" || m.request != r.id {
		return m
	}
	t := &m.trust
	if r.loading && t.phase == trustBlockedLoading {
		if r.notice != "" {
			t.err = r.notice
			t.phase = trustBlockResult
			t.blockReturn = trustBlockedList
		} else {
			t.blocked = r.rows
			t.phase = trustBlockedList
		}
	} else if !r.loading && t.phase == trustBlockWorking {
		t.phase = trustBlockResult
		t.err = r.notice
	}
	return m
}

func validBlockedTrustPin(pin string) bool {
	b, err := hex.DecodeString(pin)
	return err == nil && len(b) == 32 && pin == strings.ToLower(pin)
}

func (m screen) blockReviewPages() ([][]string, bool) {
	t := m.trust
	if m.width < 32 || m.height < 8 {
		return nil, false
	}
	var lines []string
	if t.phase == trustConfirmBlock {
		p := t.working
		if p.Name == "" || !validBlockedTrustPin(p.Fingerprint) {
			return nil, false
		}
		lines = []string{"Block paired identity", "Name: " + strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Fingerprint,
			"Remove trust, permissions and grants.", "Pause matching queued transfers and watches; keep existing files and records.",
			"Previously authorized bytes may already have transferred.", "Blocked identity cannot pair under another name."}
	} else if t.phase == trustConfirmUnblock {
		p := t.blockedTarget
		if p.Name == "" || !validBlockedTrustPin(p.Fingerprint) || !validBlockedTrustPin(p.Revision) {
			return nil, false
		}
		lines = []string{"Unblock exact identity", "Name: " + strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Fingerprint, "Revision: " + p.Revision,
			"Remove this block only.", "Does not pair, restore permissions or resume work."}
	} else {
		return nil, false
	}
	var wrapped []string
	for _, line := range lines {
		for len(line) > m.width-2 {
			wrapped = append(wrapped, line[:m.width-2])
			line = line[m.width-2:]
		}
		wrapped = append(wrapped, line)
	}
	var pages [][]string
	for len(wrapped) > 0 {
		n := min(m.height-5, len(wrapped))
		pages = append(pages, wrapped[:n])
		wrapped = wrapped[n:]
	}
	return pages, t.blockPage >= 0 && t.blockPage < len(pages)
}

func (m screen) submitBlockedTrust() (screen, tea.Cmd) {
	t := m.trust
	block := t.phase == trustConfirmBlock
	m.trust.blockReturn = trustBlockedList
	if block {
		m.trust.blockReturn = trustList
	}
	m.trust.phase = trustBlockWorking
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if block {
			if _, err := client.BlockPeer(c, state, t.working.Name, t.working.Fingerprint); err != nil {
				return trustBlockedReply{id: id, notice: "Block not confirmed. Refresh trust/blocked list before retrying."}
			}
			return trustBlockedReply{id: id, notice: "Exact identity blocked. Files retained; matching waiting work paused."}
		}
		if err := client.UnblockPeer(c, state, t.blockedTarget.Fingerprint, t.blockedTarget.Revision); err != nil {
			return trustBlockedReply{id: id, notice: "Unblock not confirmed. Refresh blocked identities before retrying."}
		}
		return trustBlockedReply{id: id, notice: "Exact identity unblocked. Not paired; existing held work remains paused."}
	}
}

func (m screen) blockedTrustKey(k tea.KeyMsg) (screen, tea.Cmd) {
	t := &m.trust
	if k.Paste || k.Alt {
		return m, nil
	}
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if t.phase == trustBlockWorking {
		return m, nil
	}
	if k.Type == tea.KeyEsc {
		switch t.phase {
		case trustConfirmBlock:
			t.phase = trustList
			t.blockPage = 0
			return m, nil
		case trustConfirmUnblock:
			t.phase = trustBlockedList
			t.blockPage = 0
			return m, nil
		default:
			return m.beginTrust(trustList)
		}
	}
	switch t.phase {
	case trustBlockedList:
		switch k.String() {
		case "r":
			return m.openBlockedTrust()
		case "j", "down":
			m.page = min(m.page+1, max(0, len(t.blocked)-1))
		case "k", "up":
			m.page = max(0, m.page-1)
		case "enter":
			if m.page < len(t.blocked) {
				t.blockedTarget = t.blocked[m.page]
				t.phase = trustConfirmUnblock
				t.blockPage = 0
			}
		}
	case trustBlockResult:
		if k.String() == "r" {
			if t.blockReturn == trustBlockedList {
				return m.openBlockedTrust()
			}
			return m.beginTrust(trustList)
		}
		if k.String() == "B" {
			return m.openBlockedTrust()
		}
	case trustConfirmBlock, trustConfirmUnblock:
		if k.Type == tea.KeyEnter || k.String() == "n" {
			if t.phase == trustConfirmBlock {
				t.phase = trustList
			} else {
				t.phase = trustBlockedList
			}
			t.blockPage = 0
			return m, nil
		}
		pages, ok := m.blockReviewPages()
		if !ok {
			return m, nil
		}
		switch k.Type {
		case tea.KeyRight, tea.KeyPgDown:
			t.blockPage = min(t.blockPage+1, len(pages)-1)
		case tea.KeyLeft, tea.KeyPgUp:
			t.blockPage = max(0, t.blockPage-1)
		case tea.KeyRunes:
			if len(k.Runes) == 1 && k.Runes[0] == 'y' && t.blockPage == len(pages)-1 {
				return m.submitBlockedTrust()
			}
		}
	}
	return m, nil
}

func (m screen) blockedTrustView() string {
	t := m.trust
	var w strings.Builder
	line := func(s string) { fmt.Fprintln(&w, m.fit(s)) }
	switch t.phase {
	case trustBlockedLoading:
		line("Reading blocked identities…")
	case trustBlockWorking:
		line("Submitting exact reviewed identity once…")
		return w.String()
	case trustBlockResult:
		line(t.err)
		line("r Refresh · B Blocked identities")
	case trustBlockedList:
		line("Blocked identities · Not trusted")
		if len(t.blocked) == 0 {
			line("No blocked identities.")
		}
		count := max(1, m.height-5)
		start := m.page / count * count
		for i := start; i < len(t.blocked) && i < start+count; i++ {
			mark := "  "
			if i == m.page {
				mark = "> "
			}
			line(mark + t.blocked[i].Fingerprint[:min(12, len(t.blocked[i].Fingerprint))] + " " + strconv.QuoteToASCII(t.blocked[i].Name))
		}
		line("Enter reviews unblock · r Refresh")
	case trustConfirmBlock, trustConfirmUnblock:
		pages, ok := m.blockReviewPages()
		if !ok {
			line("Enlarge terminal to review exact identity.")
			break
		}
		for _, s := range pages[t.blockPage] {
			fmt.Fprintln(&w, s)
		}
		if t.blockPage < len(pages)-1 {
			line(fmt.Sprintf("%d/%d  Right: next", t.blockPage+1, len(pages)))
		} else {
			line(fmt.Sprintf("%d/%d  y: confirm exact identity", t.blockPage+1, len(pages)))
		}
		line("Enter, n or Esc cancels.")
		return w.String()
	}
	line("Esc: back to trusted peers")
	return w.String()
}
