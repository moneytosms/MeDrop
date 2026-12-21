package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const syncPauseMode = "Pause sync watch"

type syncPauseEditor struct {
	rows    []syncReviewWatch
	index   int
	pending string
	busy    bool
	notice  string
}

type syncPauseReply struct {
	id               int
	rows             []syncReviewWatch
	selected, notice string
}

func (m screen) openSyncPause() (screen, tea.Cmd) {
	m.mode = syncPauseMode
	m.syncPause = syncPauseEditor{}
	return m.loadSyncPause("")
}

func (m screen) loadSyncPause(id string) (screen, tea.Cmd) {
	m.request++
	m.syncPause.busy, m.syncPause.pending = true, ""
	ctx, state, request := m.ctx, m.state, m.request
	return m, func() tea.Msg {
		reply := syncPauseReply{id: request, selected: id}
		posted := false
		if id != "" {
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			_, err := client.Call(c, state, http.MethodPost, "sync/watches", map[string]string{"action": "pause", "id": id})
			cancel()
			posted = err == nil
			reply.notice = "Could not confirm pause. Refresh before retrying."
		}
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodGet, "sync/watches", nil)
		if err != nil || json.Unmarshal(raw, &reply.rows) != nil || reply.rows == nil {
			reply.rows = nil
			if id == "" {
				reply.notice = "Watch list unavailable."
			}
			return reply
		}
		sort.Slice(reply.rows, func(i, j int) bool { return reply.rows[i].ID < reply.rows[j].ID })
		for i, row := range reply.rows {
			if row.ID == "" || i > 0 && row.ID == reply.rows[i-1].ID {
				reply.rows, reply.notice = nil, "Watch list unavailable."
				return reply
			}
			if posted && row.ID == id && row.Paused {
				reply.notice = "Watch is paused."
			}
		}
		return reply
	}
}

func (m screen) onSyncPause(reply syncPauseReply) screen {
	if m.mode != syncPauseMode || reply.id != m.request {
		return m
	}
	m.syncPause = syncPauseEditor{rows: reply.rows, notice: reply.notice}
	for i, row := range reply.rows {
		if row.ID == reply.selected {
			m.syncPause.index = i
		}
	}
	return m
}

func (m screen) syncPauseKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if m.syncPause.busy {
		return m, nil
	}
	if m.syncPause.pending != "" {
		switch key.String() {
		case "n", "esc":
			m.syncPause.pending = ""
		case "y":
			return m.loadSyncPause(m.syncPause.pending)
		}
		return m, nil
	}
	switch key.String() {
	case "esc":
		return m.loadSyncReview()
	case "r":
		return m.loadSyncPause("")
	case "j", "down":
		if m.syncPause.index+1 < len(m.syncPause.rows) {
			m.syncPause.index++
		}
	case "k", "up":
		if m.syncPause.index > 0 {
			m.syncPause.index--
		}
	case "p":
		if rows, index := m.syncPause.rows, m.syncPause.index; index < len(rows) && !rows[index].Paused {
			m.syncPause.pending = rows[index].ID
		}
	}
	return m, nil
}

func (m screen) syncPauseView() string {
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(syncPauseMode)
	if m.syncPause.busy {
		line("Working...")
		return b.String()
	}
	if m.syncPause.notice != "" {
		line(m.syncPause.notice)
	}
	if rows, index := m.syncPause.rows, m.syncPause.index; index < len(rows) {
		row := rows[index]
		line(fmt.Sprintf("Watch %d/%d", index+1, len(rows)))
		line("ID: " + strconv.QuoteToASCII(row.ID))
		line("Peer: " + strconv.QuoteToASCII(row.Peer))
		line("Grant: " + strconv.QuoteToASCII(row.Grant))
		if row.Paused {
			line("Paused")
		}
		if m.syncPause.pending != "" {
			line("May stop an active sync.")
			line("y Confirm   n/esc Back")
			return b.String()
		}
		if !row.Paused {
			line("p Pause")
		}
	} else if m.syncPause.notice == "" {
		line("No outgoing watches.")
	}
	line("j/k Browse   r Refresh")
	line("esc Back")
	return b.String()
}
