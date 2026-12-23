package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const queueConfirmMode = "Confirm queue action"

type queueConfirmation struct {
	action               string
	row                  choice
	phase, after, notice string
}
type queueExpiryReply struct {
	id     int
	notice string
}

func (m screen) confirmQueue(action string, row choice) screen {
	m.mode, m.title = queueConfirmMode, queueConfirmMode
	m.pendingQueue = queueConfirmation{action: action, row: row, phase: "review"}
	if action == "expire" {
		m.pendingQueue.phase = "input"
	}
	return m
}
func validQueueExpiry(value string) bool {
	if value == "never" {
		return true
	}
	d, e := time.ParseDuration(value)
	return e == nil && d >= time.Second && d <= 720*time.Hour
}
func (m screen) queueConfirmRows() ([]string, bool) {
	p := m.pendingQueue
	width, height := m.width, m.height
	if width == 0 {
		width = 80
	}
	if height == 0 {
		height = 24
	}
	if width < 32 || height < 8 || p.row.Value == "" {
		return nil, false
	}
	values := []string{"Action: " + p.action, "Selected: " + strconv.QuoteToASCII(p.row.Label), "Transfer ID: " + strconv.QuoteToASCII(p.row.Value)}
	if p.action == "expire" {
		if !validQueueExpiry(p.after) {
			return nil, false
		}
		if p.after == "never" {
			values = append(values, "Remove expiry. Waiting transfer may remain queued indefinitely.")
		} else {
			values = append(values, "Expire after: "+p.after, "Waiting transfer cannot send after its deadline.")
		}
	}
	rows := []string{}
	for _, s := range values {
		for len(s) > width-2 {
			rows = append(rows, s[:width-2])
			s = s[width-2:]
		}
		rows = append(rows, s)
	}
	return rows, len(rows)+4 <= height
}
func (m screen) submitQueueExpiry() (screen, tea.Cmd) {
	p := m.pendingQueue
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.pendingQueue.phase = "working"
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		start := time.Now()
		raw, e := client.Call(c, state, http.MethodPost, "queue", map[string]string{"id": p.row.Value, "action": "expire", "after": p.after})
		end := time.Now()
		fail := queueExpiryReply{id: id, notice: "Expiry update not confirmed. Refresh the queue before retrying."}
		var fields map[string]json.RawMessage
		if e != nil || json.Unmarshal(raw, &fields) != nil {
			return fail
		}
		var r struct {
			ID, Status string
			Expires    *time.Time
		}
		if json.Unmarshal(raw, &r) != nil || r.ID != p.row.Value || (r.Status != "queued" && r.Status != "paused") {
			return fail
		}
		if p.after == "never" {
			if r.Expires != nil {
				return fail
			}
			return queueExpiryReply{id: id, notice: "Waiting transfer expiry removed."}
		}
		d, e := time.ParseDuration(p.after)
		if e != nil || r.Expires == nil || r.Expires.Before(start.Add(d).Add(-2*time.Second)) || r.Expires.After(end.Add(d).Add(2*time.Second)) {
			return fail
		}
		return queueExpiryReply{id: id, notice: "Transfer expiry confirmed: " + r.Expires.UTC().Format(time.RFC3339)}
	}
}
func (m screen) onQueueExpiry(r queueExpiryReply) screen {
	if m.mode == queueConfirmMode && m.request == r.id && m.pendingQueue.phase == "working" {
		m.pendingQueue.phase, m.pendingQueue.notice = "result", r.notice
	}
	return m
}
func (m screen) queueConfirmKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := &m.pendingQueue
	if key.Alt || key.Paste && p.phase != "input" {
		return m, nil
	}
	if !key.Paste {
		switch key.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc":
			if p.phase == "working" {
				return m, nil
			}
			if p.phase == "result" {
				m.pendingQueue = queueConfirmation{}
				return m.selectFrom("queue actions")
			}
			m.pendingQueue = queueConfirmation{}
			m.mode, m.title = "queue actions", "queue actions"
			return m, nil
		}
	}
	if p.phase == "input" {
		switch key.Type {
		case tea.KeyEnter:
			if !key.Paste {
				if validQueueExpiry(p.after) {
					p.phase, p.notice = "review", ""
				} else {
					p.notice = "Use never or a duration from 1s to 720h."
				}
			}
		case tea.KeyCtrlU:
			p.after = ""
		case tea.KeyBackspace:
			if len(p.after) > 0 {
				_, n := utf8.DecodeLastRuneInString(p.after)
				p.after = p.after[:len(p.after)-n]
			}
		case tea.KeyRunes:
			s := string(key.Runes)
			if len(p.after)+len(s) <= 48 && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl) {
				p.after += s
				p.notice = ""
			} else {
				p.after = ""
				p.notice = "Invalid or oversized lifetime cleared."
			}
		}
		return m, nil
	}
	if p.phase != "review" {
		return m, nil
	}
	switch key.String() {
	case "n":
		if p.action == "expire" {
			p.phase = "input"
		} else {
			m.pendingQueue = queueConfirmation{}
			m.mode, m.title = "queue actions", "queue actions"
		}
	case "y":
		if _, ok := m.queueConfirmRows(); !ok {
			return m, nil
		}
		if p.action == "expire" {
			return m.submitQueueExpiry()
		}
		pending := *p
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
	p := m.pendingQueue
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(productDisplayName + " / Confirm queue action")
	if p.notice != "" {
		line(p.notice)
	}
	switch p.phase {
	case "input":
		line("Waiting transfer: " + strconv.QuoteToASCII(p.row.Label))
		line("Expiry: never or a duration (1s to 720h)")
		line(strconv.QuoteToASCII(p.after))
		line("Enter Review  Ctrl+U Clear")
	case "review":
		rows, ok := m.queueConfirmRows()
		if !ok {
			line("Enlarge terminal to review.")
		} else {
			for _, r := range rows {
				line(r)
			}
			line("y Confirm  n Back (default No)")
		}
	case "working":
		line("Updating expiry once…")
		return b.String()
	case "result":
		line("Esc Refresh queue")
		return b.String()
	}
	line("esc Back")
	return b.String()
}
