package tui

import (
	"context"
	"deviceshare/internal/client"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const archiveInboxMode = "Archived inbox receipts"

type archiveInboxDraft struct {
	phase, notice string
	rows          []client.ArchivedInboxReceipt
	index, offset int
}
type archiveInboxReply struct {
	id                int
	loading, restored bool
	rows              []client.ArchivedInboxReceipt
	notice            string
}

func (m screen) openArchiveInbox() (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = archiveInboxMode, archiveInboxMode, nil
	m.archiveInbox = archiveInboxDraft{phase: "loading"}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		rows, e := client.ArchivedInboxReceipts(c, state)
		fail := archiveInboxReply{id: id, loading: true, notice: "Archived inbox unavailable. Nothing changed."}
		if e != nil {
			return fail
		}
		for _, r := range rows {
			if r.Name == "" || len(r.Name) > 4096 || len(r.Sender) > 100 || len(r.Kind) > 32 || !utf8.ValidString(r.Name+r.Sender+r.Kind) {
				return fail
			}
		}
		return archiveInboxReply{id: id, loading: true, rows: rows}
	}
}
func (m screen) onArchiveInbox(r archiveInboxReply) screen {
	if m.mode != archiveInboxMode || m.request != r.id {
		return m
	}
	d := &m.archiveInbox
	if d.phase == "loading" && r.loading {
		d.phase, d.rows, d.notice = "select", r.rows, r.notice
		if r.notice != "" || len(r.rows) == 0 {
			d.phase = "result"
			if d.notice == "" {
				d.notice = "No archived receipts."
			}
		}
	} else if d.phase == "restoring" && !r.loading {
		d.phase = "result"
		if r.restored {
			d.notice = "Receipt restored to inbox visibility. File bytes were not restored or verified."
		} else {
			d.notice = "Restoration unconfirmed. Refresh the inbox before retrying."
		}
	}
	return m
}
func (m screen) archiveReviewRows() ([]string, bool) {
	d := m.archiveInbox
	if m.width < 42 || m.height < 10 || d.index < 0 || d.index >= len(d.rows) {
		return nil, false
	}
	r := d.rows[d.index]
	values := []string{"Name: " + strconv.QuoteToASCII(r.Name), "Sender: " + strconv.QuoteToASCII(r.Sender), "Kind: " + strconv.QuoteToASCII(r.Kind), fmt.Sprintf("Receipt size: %d bytes", r.Size), "Received: " + r.Received.UTC().Format(time.RFC3339), "Transfer key: " + r.Key, "Digest: " + r.Digest, "Restore receipt visibility only. No bytes are read, restored, deleted or verified."}
	return groupWrapRows(values, m.width), true
}
func (m screen) archiveInboxKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.archiveInbox
	if k.Paste || k.Alt {
		return m, nil
	}
	if d.phase == "restoring" {
		return m, nil
	}
	switch k.String() {
	case "esc", "ctrl+c":
		m.request++
		m.archiveInbox = archiveInboxDraft{}
		m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
		if k.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil
	}
	switch d.phase {
	case "select":
		if len(d.rows) == 0 {
			return m, nil
		}
		switch k.String() {
		case "j", "down":
			d.index = min(d.index+1, len(d.rows)-1)
		case "k", "up":
			d.index = max(0, d.index-1)
		case "enter":
			if _, ok := m.archiveReviewRows(); ok {
				d.phase, d.offset = "review", 0
			}
		}
	case "review":
		rows, ok := m.archiveReviewRows()
		if !ok {
			return m, nil
		}
		h := m.groupSendHeight()
		last := max(0, len(rows)-h)
		switch k.String() {
		case "j", "down":
			d.offset = min(last, d.offset+1)
		case "k", "up":
			d.offset = max(0, d.offset-1)
		case "pgdown":
			d.offset = min(last, d.offset+h)
		case "pgup":
			d.offset = max(0, d.offset-h)
		case "n", "enter":
			d.phase, d.offset = "select", 0
		case "y":
			if d.offset != last || k.Type != tea.KeyRunes || len(k.Runes) != 1 {
				return m, nil
			}
			r := d.rows[d.index]
			d.phase = "restoring"
			m.request++
			id, ctx, state := m.request, m.ctx, m.state
			return m, func() tea.Msg {
				c, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				e := client.RestoreInbox(c, state, r.Key, r.Digest)
				return archiveInboxReply{id: id, restored: e == nil}
			}
		}
	case "result":
		if k.String() == "r" {
			return m.openArchiveInbox()
		}
	}
	return m, nil
}
func (m screen) archiveInboxView() string {
	d := m.archiveInbox
	var b strings.Builder
	line := func(v string) { fmt.Fprintln(&b, m.fit(v)) }
	line(archiveInboxMode)
	switch d.phase {
	case "loading":
		line("Reading archived receipt metadata...")
	case "select":
		if d.index >= 0 && d.index < len(d.rows) {
			r := d.rows[d.index]
			line(fmt.Sprintf("Receipt %d/%d", d.index+1, len(d.rows)))
			line(strconv.QuoteToASCII(r.Name))
			line("From: " + strconv.QuoteToASCII(r.Sender))
			line("j/k Choose  Enter Review restore")
		}
	case "review":
		rows, ok := m.archiveReviewRows()
		if !ok {
			line("Enlarge terminal to review all receipt metadata.")
			break
		}
		h := m.groupSendHeight()
		start := min(d.offset, max(0, len(rows)-h))
		end := min(len(rows), start+h)
		for _, r := range rows[start:end] {
			line(r)
		}
		if end == len(rows) {
			line("y Restore visibility  n Back (default No)")
		} else {
			line("Scroll through the exact receipt")
		}
		if len(rows) > h {
			line("j/k Scroll  PgUp/PgDn Page")
		}
	case "restoring":
		line("Waiting for exact receipt restoration...")
		return b.String()
	case "result":
		line(d.notice)
		line("r Reload archived receipts")
	}
	line("Esc Back")
	return b.String()
}
