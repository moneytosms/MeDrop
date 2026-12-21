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
