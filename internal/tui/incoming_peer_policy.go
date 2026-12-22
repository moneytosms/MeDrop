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

type incomingPeerPolicyState struct {
	phase, notice, desired string
	view                   client.IncomingPolicyView
	target                 client.IncomingPeerPolicyRow
	index, page            int
}
type incomingPeerPolicyReply struct {
	id          int
	loading, ok bool
	view        client.IncomingPolicyView
	notice      string
}

func (m screen) openIncomingPeerPolicies() (screen, tea.Cmd) {
	m.incomingReview.phase = "peer-policy"
	m.incomingReview.peer = incomingPeerPolicyState{phase: "loading"}
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		v, e := client.ListIncomingPeerPolicies(c, state)
		if e != nil {
			return incomingPeerPolicyReply{id: id, loading: true, notice: "Per-device incoming policies unavailable."}
		}
		return incomingPeerPolicyReply{id: id, loading: true, ok: true, view: v}
	}
}
func (m screen) onIncomingPeerPolicy(r incomingPeerPolicyReply) screen {
	if m.mode != incomingReviewMode || m.incomingReview.phase != "peer-policy" || m.request != r.id {
		return m
	}
	d := &m.incomingReview.peer
	if r.loading && d.phase == "loading" {
		if r.ok {
			*d = incomingPeerPolicyState{phase: "list", view: r.view}
		} else {
			*d = incomingPeerPolicyState{phase: "result", notice: r.notice}
		}
	} else if !r.loading && d.phase == "working" {
		*d = incomingPeerPolicyState{phase: "result", notice: r.notice}
	}
	return m
}
func (m screen) incomingPeerPolicyPages() ([][]string, bool) {
	d := m.incomingReview.peer
	if m.width < 32 || m.height < 8 || d.view.DefaultRequireApproval == nil || d.target.RequireApproval == nil {
		return nil, false
	}
	q := strconv.QuoteToASCII
	effective := client.IncomingEffectivePolicy(d.desired, *d.view.DefaultRequireApproval)
	lines := []string{"Review exact peer incoming policy", "Peer: " + q(d.target.Peer), "Fingerprint: " + d.target.Fingerprint, fmt.Sprintf("Current: %s (review: %t)", d.target.Mode, *d.target.RequireApproval), fmt.Sprintf("New: %s (review: %t)", d.desired, effective), fmt.Sprintf("Default review: %t", *d.view.DefaultRequireApproval), "Existing native incoming review notices and leases will be invalidated.", "If effective review is off, permitted native transfers from this peer can arrive automatically, including queued items.", "Trust and separate sync/browser/clipboard-offer permissions are unchanged."}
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
	return pages, d.page >= 0 && d.page < len(pages)
}
func (m screen) submitIncomingPeerPolicy() (screen, tea.Cmd) {
	d := m.incomingReview.peer
	m.incomingReview.peer = incomingPeerPolicyState{phase: "working"}
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if e := client.SetIncomingPeerPolicy(c, state, d.view, d.target, d.desired); e != nil {
			return incomingPeerPolicyReply{id: id, notice: "Peer policy not confirmed. Reload before retrying."}
		}
		return incomingPeerPolicyReply{id: id, ok: true, notice: "Exact peer incoming policy saved."}
	}
}
func (m screen) incomingPeerPolicyKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.incomingReview.peer
	if k.Paste || k.Alt {
		return m, nil
	}
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if k.Type == tea.KeyEsc {
		if d.phase == "working" {
			return m, nil
		}
		if d.phase == "review" {
			d.phase = "list"
			d.page = 0
			return m, nil
		}
		return m.openIncomingReview()
	}
	switch d.phase {
	case "result":
		if k.String() == "r" {
			return m.openIncomingPeerPolicies()
		}
	case "list":
		switch k.String() {
		case "r":
			return m.openIncomingPeerPolicies()
		case "j", "down":
			d.index = min(d.index+1, max(0, len(d.view.Peers)-1))
		case "k", "up":
			d.index = max(0, d.index-1)
		case "i", "m", "a":
			if d.index >= len(d.view.Peers) {
				return m, nil
			}
			desired := map[string]string{"i": "inherit", "m": "manual", "a": "automatic"}[k.String()]
			row := d.view.Peers[d.index]
			if row.Mode == desired {
				d.notice = "Already set."
				return m, nil
			}
			d.target, d.desired, d.phase, d.page = row, desired, "review", 0
		}
	case "review":
		if k.String() == "n" || k.Type == tea.KeyEnter {
			d.phase = "list"
			d.page = 0
			return m, nil
		}
		pages, ok := m.incomingPeerPolicyPages()
		if !ok {
			return m, nil
		}
		switch k.Type {
		case tea.KeyRight, tea.KeyPgDown:
			d.page = min(d.page+1, len(pages)-1)
		case tea.KeyLeft, tea.KeyPgUp:
			d.page = max(0, d.page-1)
		case tea.KeyRunes:
			if len(k.Runes) == 1 && k.Runes[0] == 'y' && d.page == len(pages)-1 {
				return m.submitIncomingPeerPolicy()
			}
		}
	}
	return m, nil
}
func (m screen) incomingPeerPolicyView() string {
	d := m.incomingReview.peer
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line("Per-device incoming policies")
	switch d.phase {
	case "loading":
		line("Reading per-device policies...")
	case "working":
		line("Saving exact policy once...")
		return b.String()
	case "result":
		line(d.notice)
		line("r Reload")
	case "list":
		if d.view.DefaultRequireApproval != nil {
			line(fmt.Sprintf("Default review: %t", *d.view.DefaultRequireApproval))
		}
		if len(d.view.Peers) == 0 {
			line("No paired peers.")
		}
		count := max(1, m.height-8)
		start := d.index / count * count
		for i := start; i < len(d.view.Peers) && i < start+count; i++ {
			p := d.view.Peers[i]
			mark := "  "
			if i == d.index {
				mark = "> "
			}
			line(fmt.Sprintf("%s%s %s (review: %t)", mark, strconv.QuoteToASCII(p.Peer), p.Mode, *p.RequireApproval))
		}
		if d.notice != "" {
			line(d.notice)
		}
		line("j/k Move  i Review inherit")
		line("m Review manual  a Review automatic")
		line("r Refresh")
	case "review":
		pages, ok := m.incomingPeerPolicyPages()
		if !ok {
			line("Enlarge terminal to review.")
			break
		}
		for _, row := range pages[d.page] {
			line(row)
		}
		if d.page < len(pages)-1 {
			line(fmt.Sprintf("%d/%d  Right: next page", d.page+1, len(pages)))
		} else {
			line(fmt.Sprintf("%d/%d  y Save exact policy", d.page+1, len(pages)))
		}
		line("Enter, n, Esc: cancel review")
	}
	line("Esc Back")
	return b.String()
}
