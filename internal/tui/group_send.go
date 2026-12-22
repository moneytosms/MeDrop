package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const groupSendMode = "Send to reviewed group"

type groupSendDraft struct {
	phase, group, path, notice string
	members                    []client.ReviewedGroupMember
	adhoc                      bool
	candidates                 []client.ReviewedGroupMember
	selected                   map[string]bool
	index                      int
	result                     client.ReviewedGroupQueueResult
	offset                     int
	cancel                     context.CancelFunc
}
type groupSendReply struct {
	id      int
	loading bool
	members []client.ReviewedGroupMember
	result  client.ReviewedGroupQueueResult
	notice  string
}

func (m screen) openGroupSend(group string) (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = groupSendMode, groupSendMode, nil
	m.target = choice{}
	m.groupSend = groupSendDraft{phase: "loading", group: group}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		members, e := client.ResolveReviewedSendGroup(c, state, group)
		if e != nil {
			return groupSendReply{id: id, loading: true, notice: "Group membership unavailable. No queue requests made."}
		}
		return groupSendReply{id: id, loading: true, members: members}
	}
}
func (m screen) openAdHocSend() (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = groupSendMode, "Send to selected devices", nil
	m.target = choice{}
	m.groupSend = groupSendDraft{phase: "loading", adhoc: true, selected: map[string]bool{}}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		members, e := client.ListReviewablePeers(c, state)
		if e != nil || len(members) == 0 {
			return groupSendReply{id: id, loading: true, notice: "No paired recipients available. No queue requests made."}
		}
		return groupSendReply{id: id, loading: true, members: members}
	}
}
func (m screen) onGroupSend(r groupSendReply) screen {
	if m.mode != groupSendMode || m.request != r.id {
		return m
	}
	d := &m.groupSend
	if r.loading && d.phase == "loading" {
		if r.notice != "" {
			d.phase, d.notice = "result", r.notice
		} else if d.adhoc {
			d.phase, d.candidates = "select", r.members
		} else {
			d.phase, d.members = "path", r.members
		}
		return m
	}
	if !r.loading && d.phase == "working" {
		d.phase, d.result, d.offset, d.cancel, d.notice = "result", r.result, 0, nil, ""
	}
	return m
}
func (m screen) groupSendReviewRows() ([]string, bool) {
	d := m.groupSend
	if m.width < 42 || m.height < 10 || len(d.members) == 0 || len(d.members) > 64 {
		return nil, false
	}
	values := []string{"Group: " + strconv.QuoteToASCII(d.group), "Source: " + strconv.QuoteToASCII(d.path), fmt.Sprintf("Recipients: %d exact paired identities", len(d.members))}
	if d.adhoc {
		values[0] = "Individually selected devices (not a saved group)"
	}
	for _, p := range d.members {
		values = append(values, "Peer: "+strconv.QuoteToASCII(p.Name), "Fingerprint: "+p.Fingerprint)
	}
	values = append(values, "Normal file/folder queue, not a frozen snapshot. Nested hidden entries excluded.", "Separate sends; receiver conflict policy applies, no new overwrite grant.", "Membership checked at each enqueue. A change stops remaining attempts.", "Partial results possible. Inspect the queue before retrying.")
	if d.adhoc {
		values[len(values)-2] = "Every selected identity checked at each enqueue. A change stops remaining attempts."
	}
	return groupWrapRows(values, m.width), true
}
func groupWrapRows(values []string, width int) []string {
	width = max(1, width-2)
	rows := []string{}
	for _, s := range values {
		for len(s) > width {
			rows = append(rows, s[:width])
			s = s[width:]
		}
		rows = append(rows, s)
	}
	return rows
}
func (m screen) groupSendHeight() int { return max(1, m.height-6) }
func (m screen) submitGroupSend() (screen, tea.Cmd) {
	d := m.groupSend
	m.request++
	id, state := m.request, m.state
	ctx, cancel := context.WithTimeout(m.ctx, 2*time.Minute)
	m.groupSend.phase, m.groupSend.notice, m.groupSend.cancel = "working", "", cancel
	return m, func() tea.Msg {
		defer cancel()
		var result client.ReviewedGroupQueueResult
		if d.adhoc {
			result = client.QueueReviewedPeers(ctx, state, d.path, d.members)
		} else {
			result = client.QueueReviewedGroup(ctx, state, d.group, d.path, d.members)
		}
		return groupSendReply{id: id, result: result}
	}
}
func (m screen) groupSendKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.groupSend
	if k.Alt || k.Paste && d.phase != "path" {
		return m, nil
	}
	if !k.Paste {
		switch k.String() {
		case "esc", "ctrl+c":
			if d.phase == "working" {
				if d.cancel != nil {
					d.cancel()
					d.notice = "Stopping further attempts. Current receipt may be unconfirmed."
				}
				return m, nil
			}
			m.request++
			m.groupSend = groupSendDraft{}
			m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
			if k.String() == "ctrl+c" {
				return m, tea.Quit
			}
			return m, nil
		}
	}
	switch d.phase {
	case "select":
		if k.Paste || len(d.candidates) == 0 || m.width < 42 || m.height < 10 {
			return m, nil
		}
		switch k.String() {
		case "j", "down":
			d.index = min(d.index+1, len(d.candidates)-1)
		case "k", "up":
			d.index = max(0, d.index-1)
		case " ":
			p := d.candidates[d.index]
			if d.selected[p.Name] {
				delete(d.selected, p.Name)
			} else {
				for _, other := range d.candidates {
					if d.selected[other.Name] && other.Fingerprint == p.Fingerprint {
						d.notice = "That identity is already selected."
						return m, nil
					}
				}
				d.selected[p.Name] = true
			}
			d.notice = ""
		case "enter":
			if len(d.selected) < 2 {
				d.notice = "Select at least two distinct paired identities."
				return m, nil
			}
			d.members = nil
			for _, p := range d.candidates {
				if d.selected[p.Name] {
					d.members = append(d.members, p)
				}
			}
			d.phase, d.notice = "path", ""
		}
	case "path":
		switch k.Type {
		case tea.KeyEnter:
			if !k.Paste {
				if e := client.ValidateReviewedGroupSource(d.path); e != nil {
					d.notice = e.Error()
				} else {
					d.phase, d.notice, d.offset = "review", "", 0
				}
			}
		case tea.KeyCtrlU:
			d.path = ""
			d.notice = ""
		case tea.KeyBackspace:
			if len(d.path) > 0 {
				_, n := utf8.DecodeLastRuneInString(d.path)
				d.path = d.path[:len(d.path)-n]
			}
		case tea.KeyRunes, tea.KeySpace:
			s := string(k.Runes)
			if k.Type == tea.KeySpace {
				s = " "
			}
			if len(d.path)+len(s) <= 4096 && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n") {
				d.path += s
				d.notice = ""
			} else {
				d.path = ""
				d.notice = "Invalid or oversized path cleared."
			}
		}
	case "review":
		rows, ok := m.groupSendReviewRows()
		if !ok {
			return m, nil
		}
		last := max(0, len(rows)-m.groupSendHeight())
		switch k.String() {
		case "j", "down":
			d.offset = min(d.offset+1, last)
		case "k", "up":
			d.offset = max(0, d.offset-1)
		case "pgdown":
			d.offset = min(d.offset+m.groupSendHeight(), last)
		case "pgup":
			d.offset = max(0, d.offset-m.groupSendHeight())
		case "n", "enter":
			d.phase, d.offset = "path", 0
		case "y":
			if k.Type == tea.KeyRunes && len(k.Runes) == 1 && d.offset == last {
				return m.submitGroupSend()
			}
		}
	case "result":
		rows := m.groupResultRows()
		last := max(0, len(rows)-m.groupSendHeight())
		switch k.String() {
		case "j", "down":
			d.offset = min(d.offset+1, last)
		case "k", "up":
			d.offset = max(0, d.offset-1)
		case "pgdown":
			d.offset = min(d.offset+m.groupSendHeight(), last)
		case "pgup":
			d.offset = max(0, d.offset-m.groupSendHeight())
		}
	}
	return m, nil
}
func (m screen) groupResultRows() []string {
	d := m.groupSend
	var values []string
	r := d.result
	switch r.Preflight {
	case "stale":
		if d.adhoc {
			values = append(values, "Selected identities changed. No queue requests made.")
		} else {
			values = append(values, "Group membership changed. No queue requests made.")
		}
	case "unavailable":
		values = append(values, "Recipient review unavailable. No queue requests made.")
	case "invalid":
		values = append(values, "Source or reviewed recipients invalid. No queue requests made.")
	case "cancelled":
		values = append(values, "Stopped before queueing.")
	case "matched":
		queued, unknown, notAttempted := 0, 0, 0
		for _, v := range r.Receipts {
			switch v.State {
			case client.GroupQueueConfirmed:
				queued++
			case client.GroupQueueUnconfirmed:
				unknown++
			default:
				notAttempted++
			}
		}
		values = append(values, fmt.Sprintf("Confirmed queued %d; unconfirmed %d; not attempted %d", queued, unknown, notAttempted), "Queued is not delivery. Inspect transfers before retrying.")
	}
	for _, v := range r.Receipts {
		label := strconv.QuoteToASCII(v.Peer)
		switch v.State {
		case client.GroupQueueConfirmed:
			values = append(values, label+": queued", "Transfer ID: "+v.JobID)
		case client.GroupQueueUnconfirmed:
			values = append(values, label+": unconfirmed (may have queued)")
		default:
			values = append(values, label+": not attempted")
		}
	}
	return groupWrapRows(values, m.width)
}
func (m screen) groupSendView() string {
	d := m.groupSend
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	if d.adhoc {
		line("Send to selected devices")
	} else {
		line(groupSendMode)
	}
	if d.notice != "" {
		line(d.notice)
	}
	switch d.phase {
	case "loading":
		line("Resolving current paired members…")
	case "select":
		if m.width < 42 || m.height < 10 {
			line("Enlarge terminal to select devices.")
			break
		}
		if len(d.candidates) > 0 {
			p := d.candidates[d.index]
			line(fmt.Sprintf("Device %d/%d • Selected %d", d.index+1, len(d.candidates), len(d.selected)))
			mark := "[ ]"
			if d.selected[p.Name] {
				mark = "[x]"
			}
			line(mark + " " + strconv.QuoteToASCII(p.Name))
			for _, r := range groupWrapRows([]string{"Fingerprint: " + p.Fingerprint}, m.width) {
				line(r)
			}
			line("j/k Next/Previous  Space Select/Deselect")
			line("Enter Continue (2+ selected)")
		}
	case "path":
		if d.adhoc {
			line("Individually selected devices (not a saved group)")
		} else {
			line("Group: " + strconv.QuoteToASCII(d.group))
		}
		line(fmt.Sprintf("%d paired recipients. Enter an absolute file or folder path.", len(d.members)))
		line(strconv.QuoteToASCII(d.path))
		line("Enter Review  Ctrl+U Clear")
	case "review":
		rows, ok := m.groupSendReviewRows()
		if !ok {
			line("Enlarge terminal to review all identities and source.")
			break
		}
		height := m.groupSendHeight()
		start := min(d.offset, max(0, len(rows)-height))
		end := min(len(rows), start+height)
		for _, r := range rows[start:end] {
			line(r)
		}
		if end == len(rows) {
			line("y Queue reviewed sends  n Back (default No)")
		} else {
			line("Scroll through reviewed recipients")
		}
		if len(rows) > height {
			line("j/k Scroll  PgUp/PgDn Page")
		}
	case "working":
		line("Queueing reviewed recipients, one at a time…")
		line("Esc Stop further attempts; current receipt may be unconfirmed")
		return b.String()
	case "result":
		rows := m.groupResultRows()
		height := m.groupSendHeight()
		start := min(d.offset, max(0, len(rows)-height))
		for _, r := range rows[start:min(len(rows), start+height)] {
			line(r)
		}
		if len(rows) > height {
			line("j/k Scroll  PgUp/PgDn Page")
		}
	}
	line("Esc Back")
	return b.String()
}
