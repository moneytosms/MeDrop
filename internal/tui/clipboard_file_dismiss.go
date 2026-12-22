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

const fileDismissMode = "Dismiss clipboard file request"

type fileDismissState struct {
	phase  string
	notice client.ClipboardRequestNotice
	text   string
}

type fileDismissReply struct {
	id     int
	notice client.ClipboardRequestNotice
	text   string
}

func (m screen) openFileDismiss() (screen, tea.Cmd) {
	m.request++
	m.mode, m.choices = fileDismissMode, nil
	m.fileDismiss = fileDismissState{phase: "loading"}
	ctx, state, id := m.ctx, m.state, m.request
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		rows, err := client.ClipboardRequestNotices(c, state)
		if err != nil {
			return fileDismissReply{id: id, text: "Could not read the notice. Nothing was dismissed."}
		}
		if len(rows) != 1 || !rows[0].Expires.After(time.Now()) {
			return fileDismissReply{id: id, text: "No current notice to dismiss."}
		}
		return fileDismissReply{id: id, notice: rows[0]}
	}
}

func (m screen) onFileDismiss(r fileDismissReply) screen {
	if m.mode != fileDismissMode || m.request != r.id {
		return m
	}
	switch m.fileDismiss.phase {
	case "loading":
		if r.text == "" && r.notice.ID != "" && r.notice.Expires.After(time.Now()) {
			m.fileDismiss = fileDismissState{phase: "review", notice: r.notice}
			return m
		}
		if r.text == "" {
			r.text = "No current notice to dismiss."
		}
	case "working":
	default:
		return m
	}
	m.fileDismiss = fileDismissState{phase: "result", text: r.text}
	return m
}

func (m screen) fileDismissKey(k tea.KeyMsg) (screen, tea.Cmd) {
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	a := m.fileDismiss
	if k.Paste || a.phase == "working" {
		return m, nil
	}
	if k.Type == tea.KeyEsc || k.String() == "n" {
		m.fileDismiss = fileDismissState{}
		return m.loadClipboardFileRequests()
	}
	if a.phase != "review" || !historyDeleteConfirmed(k) || !m.fileDismissCanReview() {
		return m, nil
	}
	if !a.notice.Expires.After(time.Now()) {
		m.fileDismiss = fileDismissState{phase: "result", text: "Notice expired. Nothing was dismissed."}
		return m, nil
	}
	m.request++
	m.fileDismiss = fileDismissState{phase: "working"}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithDeadline(ctx, a.notice.Expires)
		defer cancel()
		attempt, stop := context.WithTimeout(c, 3*time.Second)
		defer stop()
		// The daemon compares this opaque id atomically; never dismiss a new notice.
		if client.DismissClipboardRequest(attempt, state, a.notice.ID) != nil {
			return fileDismissReply{id: id, text: "Could not confirm dismissal. Refresh before retrying."}
		}
		return fileDismissReply{id: id, text: "Notice dismissed. No transfer was canceled."}
	}
}

func (m screen) fileDismissDetails() []string {
	n := m.fileDismiss.notice
	rows := []string{
		fileDismissMode,
		"Requester: " + strconv.QuoteToASCII(n.Peer),
		"Requested name: " + strconv.QuoteToASCII(n.FileRef.Name),
		fmt.Sprintf("Declared size: %d bytes", n.FileRef.SizeBytes),
		"Expires: " + n.Expires.UTC().Format(time.RFC3339),
		"Dismiss the notice only, not a transfer.",
		"y Dismiss  n / esc Cancel",
	}
	if m.width <= 1 {
		return rows
	}
	var lines []string
	for _, row := range rows {
		for len(row) > m.width-1 {
			lines = append(lines, row[:m.width-1])
			row = row[m.width-1:]
		}
		lines = append(lines, row)
	}
	return lines
}

func (m screen) fileDismissCanReview() bool {
	return m.width >= 32 && m.height > len(m.fileDismissDetails())
}

func (m screen) fileDismissView() string {
	a := m.fileDismiss
	lines := []string{fileDismissMode, "esc Back"}
	switch a.phase {
	case "loading":
		lines = []string{fileDismissMode, "Reading notice...", "esc Back"}
	case "working":
		lines = []string{fileDismissMode, "Confirming dismissal..."}
	case "review":
		if m.fileDismissCanReview() {
			lines = m.fileDismissDetails()
		} else {
			lines = []string{fileDismissMode, "Resize to review, or esc to cancel."}
		}
	case "result":
		lines = []string{fileDismissMode, a.text, "esc Back and refresh"}
	}
	for i := range lines {
		lines[i] = m.fit(lines[i])
	}
	return strings.Join(lines, "\n") + "\n"
}
