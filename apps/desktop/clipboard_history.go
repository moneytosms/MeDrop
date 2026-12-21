package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
)

type DesktopClipboardHistory struct {
	Enabled bool                           `json:"enabled"`
	Entries []DesktopClipboardHistoryEntry `json:"entries"`
}

type DesktopClipboardHistoryEntry struct {
	Peer     string    `json:"peer"`
	Format   string    `json:"format"`
	Size     int       `json:"size"`
	Received time.Time `json:"received"`
	Preview  string    `json:"preview,omitempty"`
}

// ClipboardHistory projects saved local metadata and excerpts, without
// reading the system clipboard or exposing record IDs, digests or payloads.
func (a *App) ClipboardHistory() (DesktopClipboardHistory, error) {
	empty := DesktopClipboardHistory{Entries: []DesktopClipboardHistoryEntry{}}
	var wire struct {
		Enabled *bool                          `json:"enabled"`
		Entries []DesktopClipboardHistoryEntry `json:"entries"`
	}
	unavailable := errors.New("saved clipboard history is unavailable")
	if err := a.request(context.Background(), http.MethodGet, "clipboard/history", nil, &wire); err != nil || wire.Enabled == nil {
		return empty, unavailable
	}
	if !*wire.Enabled {
		return empty, nil
	}
	if len(wire.Entries) > 200 {
		return empty, unavailable
	}
	view := DesktopClipboardHistory{Enabled: true, Entries: []DesktopClipboardHistoryEntry{}}
	for _, row := range wire.Entries {
		switch row.Format {
		case "text", "html", "url", "png":
		default:
			continue
		}
		if row.Size <= 0 || row.Size > 8<<20 || row.Received.IsZero() {
			continue
		}
		row.Peer = historySafeText(row.Peer, 80)
		if row.Format == "png" {
			row.Preview = ""
		} else {
			row.Preview = historySafeText(row.Preview, 160)
		}
		view.Entries = append(view.Entries, row)
	}
	return view, nil
}

func historySafeText(input string, count int) string {
	var result strings.Builder
	for _, ch := range input {
		if count == 0 {
			break
		}
		count--
		if unicode.IsControl(ch) || unicode.In(ch, unicode.Cf, unicode.Zl, unicode.Zp) {
			ch = ' '
		}
		result.WriteRune(ch)
	}
	return result.String()
}
