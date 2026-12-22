package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const clipboardHistoryTitle = "Clipboard history"

func (m screen) loadClipboardHistory() (screen, tea.Cmd) {
	m.request++
	m.mode, m.choices = "", nil
	m.title, m.body, m.page = clipboardHistoryTitle, "Reading...", 0
	return m, func() tea.Msg {
		return reply{clipboardHistoryTitle, describeClipboardHistory(m.ctx, m.state), m.request}
	}
}

func describeClipboardHistory(ctx context.Context, state string) string {
	raw, err := client.Call(ctx, state, http.MethodGet, "clipboard/history", nil)
	if err != nil {
		return "Clipboard history unavailable."
	}
	var data struct {
		Enabled *bool `json:"enabled"`
		Entries []struct {
			Format   string    `json:"format"`
			Size     int       `json:"size"`
			Received time.Time `json:"received"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &data); err != nil || data.Enabled == nil || data.Entries == nil || !*data.Enabled && len(data.Entries) != 0 {
		return "Clipboard history unavailable."
	}
	if !*data.Enabled {
		return "Clipboard history is disabled."
	}
	if len(data.Entries) == 0 {
		return "Clipboard history is empty."
	}
	var b strings.Builder
	b.WriteString("Recent pulls (clipboard contents hidden)\n")
	for _, entry := range data.Entries[:min(200, len(data.Entries))] {
		switch entry.Format {
		case "text", "html", "url", "png":
		default:
			continue
		}
		if entry.Size <= 0 || entry.Received.IsZero() {
			continue
		}
		fmt.Fprintf(&b, "%s  %s  %s bytes\n", entry.Received.Local().Format("2006-01-02 15:04"), entry.Format, strconv.Itoa(entry.Size))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

const clipboardHistoryConfirm = "confirm clipboard history clear"
const clipboardHistoryClearing = "clearing clipboard history"

type clipboardHistoryCleared struct {
	id   int
	body string
}

func (m screen) clipboardHistoryClearKey(key tea.KeyMsg) (screen, tea.Cmd) {
	if key.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if m.mode != clipboardHistoryConfirm || key.Paste {
		return m, nil
	}
	switch key.String() {
	case "n", "esc":
		m.mode = ""
	case "y":
		if !historyDeleteConfirmed(key) || !m.historyDeleteCanReview() {
			return m, nil
		}
		m.request++
		m.mode = clipboardHistoryClearing
		id, ctx, state := m.request, m.ctx, m.state
		return m, func() tea.Msg {
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			raw, err := client.Call(c, state, http.MethodDelete, "clipboard/history", nil)
			cancel()
			var result struct {
				Deleted *int64 `json:"deleted"`
			}
			notice := "Could not confirm deletion."
			if err == nil && json.Unmarshal(raw, &result) == nil && result.Deleted != nil && *result.Deleted >= 0 {
				notice = fmt.Sprintf("Deleted entries: %d.", *result.Deleted)
			}
			refresh, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			return clipboardHistoryCleared{id: id, body: notice + "\n\n" + describeClipboardHistory(refresh, state)}
		}
	}
	return m, nil
}

func (m screen) clipboardHistoryClearView() string {
	lines := []string{"Clipboard history", "Clearing local history..."}
	if m.mode == clipboardHistoryConfirm && !m.historyDeleteCanReview() {
		lines = []string{"Clipboard history", "Resize to review, or esc to cancel."}
	} else if m.mode == clipboardHistoryConfirm {
		lines = []string{"Clipboard history", "Delete stored entries?", "This cannot be undone.", "y Delete all", "n / esc Cancel"}
	}
	for i := range lines {
		lines[i] = m.fit(lines[i])
	}
	return strings.Join(lines, "\n") + "\n"
}
