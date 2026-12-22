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

const clipboardFileRequestsTitle = "Clipboard file requests"
const unavailableFileRequests = "Clipboard file requests unavailable."

func (m screen) loadClipboardFileRequests() (screen, tea.Cmd) {
	m.request++
	m.mode, m.choices = "", nil
	m.title, m.body, m.page = clipboardFileRequestsTitle, "Reading file requests...", 0
	ctx, state, id := m.ctx, m.state, m.request
	return m, func() tea.Msg {
		return reply{clipboardFileRequestsTitle, describeClipboardFileRequests(ctx, state), id}
	}
}

func describeClipboardFileRequests(ctx context.Context, state string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := client.Call(ctx, state, http.MethodGet, "clipboard/file-requests", nil)
	if err != nil {
		return unavailableFileRequests
	}
	return formatClipboardFileRequests(raw, time.Now())
}

func formatClipboardFileRequests(raw []byte, now time.Time) string {
	const empty = "No pending clipboard file requests."
	// Only consume display metadata; never pass raw control JSON into the view.
	var notices []struct {
		Peer    string    `json:"peer"`
		Expires time.Time `json:"expires"`
		File    *struct {
			Name string `json:"name"`
			Size *int64 `json:"size_bytes"`
		} `json:"file_ref"`
	}
	if len(raw) > 16<<10 || json.Unmarshal(raw, &notices) != nil || notices == nil || len(notices) > 1 {
		return unavailableFileRequests
	}
	if len(notices) == 0 {
		return empty
	}
	r := notices[0]
	if r.Peer == "" || len(r.Peer) > 100 || r.Expires.IsZero() || r.File == nil || r.File.Size == nil || *r.File.Size < 0 {
		return unavailableFileRequests
	}
	name := r.File.Name
	if name == "" || len(name) > 240 || name == "." || name == ".." ||
		strings.ContainsAny(name, "/\\:\x00") || strings.TrimRight(name, " .") != name {
		return unavailableFileRequests
	}
	if !r.Expires.After(now) {
		return empty
	}
	return fmt.Sprintf("Requested by: %s\nFile name: %s\nDeclared size: %d bytes\nExpires: %s\n\nReview only. This screen does not send files.\nUse a to review approval or D to review dismissal.",
		strconv.QuoteToASCII(r.Peer), strconv.QuoteToASCII(name), *r.File.Size, r.Expires.UTC().Format(time.RFC3339))
}
