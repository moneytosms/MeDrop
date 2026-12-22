package tui

import (
	"context"
	"deviceshare/internal/client"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"strconv"
	"strings"
	"time"
)

const sourceInboxMode = "Application-source inbox"

type sourceInboxDraft struct {
	phase, action, notice, preview string
	status                         *client.SourceInboxStatus
	peers                          []client.ReviewedGroupMember
	index, offset                  int
}
type sourceInboxReply struct {
	id              int
	status          *client.SourceInboxStatus
	peers           []client.ReviewedGroupMember
	notice, preview string
}

func (m screen) openSourceInbox() (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = sourceInboxMode, sourceInboxMode, nil
	m.sourceInbox = sourceInboxDraft{phase: "loading"}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		status, e := client.InspectSourceInbox(c, state)
		if e != nil {
			return sourceInboxReply{id: id, notice: "Source inbox status unavailable. No action attempted."}
		}
		var peers []client.ReviewedGroupMember
		if !*status.Enabled {
			peers, _ = client.ListReviewablePeers(c, state)
		}
		return sourceInboxReply{id: id, status: &status, peers: peers}
	}
}
func (m screen) onSourceInbox(r sourceInboxReply) screen {
	if m.mode != sourceInboxMode || m.request != r.id {
		return m
	}
	d := &m.sourceInbox
	if d.phase == "loading" {
		d.phase, d.status, d.peers, d.notice = "status", r.status, r.peers, r.notice
	}
	if d.phase == "working" {
		d.phase, d.status, d.peers, d.notice, d.preview, d.offset = "result", r.status, nil, r.notice, r.preview, 0
	}
	return m
}
func (m screen) sourceInboxRows() ([]string, bool) {
	d := m.sourceInbox
	if m.width < 42 || m.height < 10 {
		return nil, false
	}
	values := []string{"Application-owned text only. No ambient OS clipboard access.", "One volatile item, replaced by newer items, expires within 60s; off on restart."}
	if d.action == "enable" && d.phase == "review" {
		if d.index < 0 || d.index >= len(d.peers) {
			return nil, false
		}
		p := d.peers[d.index]
		values = append(values, "Enable automatic source delivery from one sender:", "Sender: "+strconv.QuoteToASCII(p.Name), "Fingerprint: "+p.Fingerprint, "Future explicitly designated source text may arrive without another prompt. No OS clipboard writes.")
	} else if d.status != nil && d.status.Enabled != nil {
		s := d.status
		if !*s.Enabled {
			values = append(values, "Receive consent: off.")
		} else {
			values = append(values, "Receive consent: enabled", "Sender: "+strconv.QuoteToASCII(s.Peer), "Fingerprint: "+s.Fingerprint, "Format: text")
			if i := s.Current; i != nil {
				values = append(values, fmt.Sprintf("Current item: %d bytes", i.Size), "Received: "+i.Received.UTC().Format(time.RFC3339), "Expires: "+i.Expires.UTC().Format(time.RFC3339), "Digest: "+i.Digest)
			} else {
				values = append(values, "No current item.")
			}
		}
		if d.phase == "review" {
			switch d.action {
			case "pause":
				values = append(values, "Pause consent for this exact sender and clear any current item from that session.")
			case "read":
				values = append(values, "Reveal only the checked current generation as escaped literal text. No clipboard write.")
			case "clear":
				values = append(values, "Clear only the checked current generation from memory. This is not secure erasure.")
			}
		}
	}
	if d.notice != "" {
		values = append(values, d.notice)
	}
	if d.phase == "result" && d.preview != "" {
		values = append(values, "Bounded escaped text preview:", d.preview)
	}
	return sourceInboxWrapRows(values, m.width), true
}
func (m screen) sourceInboxKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.sourceInbox
	if k.Alt || k.Paste {
		return m, nil
	}
	if d.phase == "working" {
		return m, nil
	}
	switch k.String() {
	case "esc", "ctrl+c":
		m.request++
		m.sourceInbox = sourceInboxDraft{}
		m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
		if k.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil
	}
	if m.width < 42 || m.height < 10 {
		return m, nil
	}
	switch d.phase {
	case "choose":
		if len(d.peers) == 0 {
			return m, nil
		}
		switch k.String() {
		case "j", "down":
			d.index = min(d.index+1, len(d.peers)-1)
		case "k", "up":
			d.index = max(0, d.index-1)
		case "enter":
			d.phase, d.action, d.offset = "review", "enable", 0
		case "n":
			d.phase, d.offset = "status", 0
		}
	case "status", "review", "result":
		rows, ok := m.sourceInboxRows()
		if !ok {
			return m, nil
		}
		h := m.sourceInboxHeight()
		last := max(0, len(rows)-h)
		switch k.String() {
		case "j", "down":
			d.offset = min(last, d.offset+1)
			return m, nil
		case "k", "up":
			d.offset = max(0, d.offset-1)
			return m, nil
		case "pgdown":
			d.offset = min(last, d.offset+h)
			return m, nil
		case "pgup":
			d.offset = max(0, d.offset-h)
			return m, nil
		}
		if d.phase == "review" {
			if k.String() == "n" || k.String() == "enter" {
				d.phase, d.offset, d.action = "status", 0, ""
				return m, nil
			}
			if k.String() != "y" || d.offset != last || k.Type != tea.KeyRunes || len(k.Runes) != 1 {
				return m, nil
			}
			action, status := d.action, d.status
			var p client.ReviewedGroupMember
			if action == "enable" {
				p = d.peers[d.index]
			} else if status == nil {
				return m, nil
			}
			d.phase, d.notice, d.preview = "working", "", ""
			m.request++
			id, ctx, state := m.request, m.ctx, m.state
			return m, func() tea.Msg {
				c, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				r := sourceInboxReply{id: id, notice: "Action not confirmed. Reload before retrying."}
				var next client.SourceInboxStatus
				var e error
				switch action {
				case "enable":
					next, e = client.EnableSourceInbox(c, state, p.Name, p.Fingerprint)
					if e == nil {
						r.notice = "Receive consent enabled for the reviewed sender."
					}
				case "pause":
					next, e = client.PauseSourceInbox(c, state, *status)
					if e == nil {
						r.notice = "Receive consent paused; volatile item cleared."
					}
				case "clear":
					next, e = client.ClearSourceInbox(c, state, *status)
					if e == nil {
						r.notice = "Checked volatile item cleared."
					}
				case "read":
					text, e := client.ReadSourceInbox(c, state, *status)
					if e == nil {
						r.notice = "Checked literal text read; no OS clipboard write."
						r.preview = clipboardTerminalExcerpt(text)
						r.status = status
					}
					return r
				default:
					return r
				}
				if e == nil {
					r.status = &next
				}
				return r
			}
		}
		if k.String() == "r" {
			return m.openSourceInbox()
		}
		if d.phase != "status" || d.status == nil || d.status.Enabled == nil {
			return m, nil
		}
		s := d.status
		switch k.String() {
		case "e":
			if !*s.Enabled && len(d.peers) > 0 {
				d.phase, d.index = "choose", 0
			}
		case "p":
			if *s.Enabled {
				d.phase, d.action, d.offset = "review", "pause", 0
			}
		case "v", "c":
			if *s.Enabled && s.Current != nil && time.Now().Before(s.Current.Expires) {
				d.phase, d.offset = "review", 0
				if k.String() == "v" {
					d.action = "read"
				} else {
					d.action = "clear"
				}
			}
		}
	}
	return m, nil
}
func (m screen) sourceInboxView() string {
	d := m.sourceInbox
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(sourceInboxMode)
	switch d.phase {
	case "loading":
		line("Reading consent and metadata only...")
	case "working":
		line("Waiting for the reviewed action...")
		return b.String()
	case "choose":
		if m.width < 42 || m.height < 10 {
			line("Enlarge terminal to choose a sender.")
			break
		}
		if d.index >= 0 && d.index < len(d.peers) {
			p := d.peers[d.index]
			line(fmt.Sprintf("Sender %d/%d", d.index+1, len(d.peers)))
			for _, v := range sourceInboxWrapRows([]string{strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Fingerprint}, m.width) {
				line(v)
			}
			line("j/k Choose  Enter Review  n Back")
		}
	default:
		rows, ok := m.sourceInboxRows()
		if !ok {
			line("Enlarge terminal to review exact metadata.")
			break
		}
		h := m.sourceInboxHeight()
		start := min(d.offset, max(0, len(rows)-h))
		end := min(len(rows), start+h)
		for _, v := range rows[start:end] {
			line(v)
		}
		if d.phase == "review" {
			if end == len(rows) {
				line("y Confirm exact action  n Back (default No)")
			} else {
				line("Scroll through the full review")
			}
		} else if d.phase == "status" && d.status != nil && d.status.Enabled != nil {
			if *d.status.Enabled {
				line("p Review pause  v Review read  c Review clear")
			} else if len(d.peers) > 0 {
				line("e Choose paired sender")
			}
			line("r Reload metadata")
		} else {
			line("r Reload metadata")
		}
		if len(rows) > h {
			line("j/k Scroll  PgUp/PgDn Page")
		}
	}
	line("Esc Back")
	return b.String()
}

func sourceInboxWrapRows(values []string, width int) []string {
	width = max(1, width-2)
	var rows []string
	for _, v := range values {
		for len(v) > width {
			rows = append(rows, v[:width])
			v = v[width:]
		}
		rows = append(rows, v)
	}
	return rows
}
func (m screen) sourceInboxHeight() int { return max(1, m.height-6) }
