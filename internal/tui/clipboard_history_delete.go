package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const historyDeleteMode = "delete one history entry"

type historyDeleteEntry struct {
	ID       string
	Format   string
	Size     int64
	Received time.Time
}

type historyDeleteState struct {
	rows     []historyDeleteEntry
	index    int
	loading  bool
	review   bool
	deleting bool
	notice   string
}

type historyDeleteLoaded struct {
	id     int
	rows   []historyDeleteEntry
	notice string
}

type historyDeleteFinished struct {
	id   int
	body string
}

func historyEntryID(id string) bool {
	if len(id) < 16 || len(id) > 80 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7') {
			return false
		}
	}
	return true
}

func (m screen) openHistoryDelete() (screen, tea.Cmd) {
	m.request++
	m.mode = historyDeleteMode
	m.historyDelete = historyDeleteState{loading: true}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodGet, "clipboard/history", nil)
		var data struct {
			Enabled *bool
			Entries []historyDeleteEntry
		}
		if err != nil || json.Unmarshal(raw, &data) != nil || data.Enabled == nil || data.Entries == nil ||
			len(data.Entries) > 200 || !*data.Enabled && len(data.Entries) != 0 {
			return historyDeleteLoaded{id: id, notice: "Clipboard history unavailable."}
		}
		if !*data.Enabled {
			return historyDeleteLoaded{id: id, notice: "Clipboard history is disabled."}
		}
		seen := make(map[string]bool, len(data.Entries))
		for _, row := range data.Entries {
			switch row.Format {
			case "text", "html", "url", "png":
			default:
				return historyDeleteLoaded{id: id, notice: "Clipboard history unavailable."}
			}
			if !historyEntryID(row.ID) || seen[row.ID] || row.Size <= 0 || row.Received.IsZero() {
				return historyDeleteLoaded{id: id, notice: "Clipboard history unavailable."}
			}
			seen[row.ID] = true
		}
		if len(data.Entries) == 0 {
			return historyDeleteLoaded{id: id, notice: "Clipboard history is empty."}
		}
		return historyDeleteLoaded{id: id, rows: data.Entries}
	}
}

func (m screen) onHistoryDeleteLoaded(msg historyDeleteLoaded) screen {
	if m.request == msg.id && m.mode == historyDeleteMode && m.historyDelete.loading {
		m.historyDelete = historyDeleteState{rows: msg.rows, notice: msg.notice}
	}
	return m
}

func (m screen) onHistoryDeleteFinished(msg historyDeleteFinished) screen {
	if m.request == msg.id && m.mode == historyDeleteMode && m.historyDelete.deleting {
		m.historyDelete = historyDeleteState{}
		m.mode, m.body, m.page = "", msg.body, 0
	}
	return m
}

func historyDeleteConfirmed(key tea.KeyMsg) bool {
	return key.Type == tea.KeyRunes && !key.Paste && len(key.Runes) == 1 && key.Runes[0] == 'y'
}

func (m screen) historyDeleteCanReview() bool {
	return m.width >= 42 && m.height >= 9
}

func (m screen) historyDeleteKey(key tea.KeyMsg) (screen, tea.Cmd) {
	if key.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if key.Paste {
		return m, nil
	}
	d := &m.historyDelete
	if d.deleting {
		return m, nil
	}
	if key.Type == tea.KeyEsc || d.review && key.String() == "n" {
		if d.review {
			d.review = false
		} else {
			m.request++
			m.mode, m.historyDelete = "", historyDeleteState{}
		}
		return m, nil
	}
	if len(d.rows) == 0 || !m.historyDeleteCanReview() {
		return m, nil
	}
	if !d.review {
		switch key.String() {
		case "up", "k":
			d.index = max(0, d.index-1)
		case "down", "j":
			d.index = min(len(d.rows)-1, d.index+1)
		case "enter":
			d.review = true
		}
		return m, nil
	}
	if !historyDeleteConfirmed(key) {
		return m, nil
	}
	row := d.rows[d.index]
	m.request++
	d.deleting, d.rows = true, nil
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		raw, err := client.Call(c, state, http.MethodDelete, "clipboard/history/"+row.ID, nil)
		cancel()
		var result struct{ Deleted int64 }
		notice := "Could not confirm deletion."
		if err == nil && json.Unmarshal(raw, &result) == nil && result.Deleted == 1 {
			notice = "Deleted one saved clipboard entry."
		}
		refresh, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return historyDeleteFinished{id: id, body: notice + "\n\n" + describeClipboardHistory(refresh, state)}
	}
}

func (m screen) historyDeleteView() string {
	d := m.historyDelete
	lines := []string{"Clipboard history"}
	switch {
	case d.deleting:
		lines = append(lines, "Deleting the selected entry...")
	case d.loading:
		lines = append(lines, "Reading history...", "esc Back")
	case d.notice != "":
		lines = append(lines, d.notice, "esc Back")
	case !m.historyDeleteCanReview():
		lines = append(lines, "Resize to review, or esc to cancel.")
	case d.review:
		row := d.rows[d.index]
		lines = append(lines, fmt.Sprintf("Delete stored entry %d of %d?", d.index+1, len(d.rows)),
			row.Received.UTC().Format(time.RFC3339Nano), fmt.Sprintf("%s  %d bytes", row.Format, row.Size),
			"Contents hidden. Cannot be undone.", "y Delete one  n / esc Cancel")
	default:
		lines = append(lines, "Select a stored entry (contents hidden).")
		limit := m.height - 4
		start := min(d.index, max(0, len(d.rows)-limit))
		for i := start; i < min(start+limit, len(d.rows)); i++ {
			row := d.rows[i]
			prefix := " "
			if i == d.index {
				prefix = ">"
			}
			lines = append(lines, fmt.Sprintf("%s%3d %s %4s %d B", prefix, i+1,
				row.Received.UTC().Format("2006-01-02 15:04:05"), row.Format, row.Size))
		}
		lines = append(lines, "j/k Select  Enter Review  esc Back")
	}
	for i := range lines {
		lines[i] = m.fit(lines[i])
	}
	return strings.Join(lines, "\n") + "\n"
}
