package main

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type DesktopClipboardHistory struct {
	Enabled bool                           `json:"enabled"`
	Entries []DesktopClipboardHistoryEntry `json:"entries"`
}

type DesktopClipboardHistoryEntry struct {
	RemovalKey string    `json:"removal_key,omitempty"`
	Peer       string    `json:"peer"`
	Format     string    `json:"format"`
	Size       int       `json:"size"`
	Received   time.Time `json:"received"`
	Preview    string    `json:"preview,omitempty"`
}

type DesktopClipboardHistoryRemoval struct {
	Removed bool `json:"removed"`
}

type DesktopClipboardHistoryClear struct {
	Cleared bool `json:"cleared"`
	Deleted int  `json:"deleted"`
}

func (a *App) clearClipboardHistory(ctx context.Context, confirm func() (bool, error)) (DesktopClipboardHistoryClear, error) {
	var result DesktopClipboardHistoryClear
	unavailable := errors.New("could not confirm the saved clipboard history was cleared")
	if !a.historyMu.TryLock() {
		return result, unavailable
	}
	defer a.historyMu.Unlock()
	ok, err := confirm()
	if err != nil {
		return result, unavailable
	}
	if !ok {
		return result, nil
	}
	a.historyEntryIDs = nil
	var wire struct {
		Deleted *int `json:"deleted"`
	}
	if err := a.request(ctx, http.MethodDelete, "clipboard/history", nil, &wire); err != nil ||
		wire.Deleted == nil || *wire.Deleted < 0 {
		return result, unavailable
	}
	return DesktopClipboardHistoryClear{Cleared: true, Deleted: *wire.Deleted}, nil
}

// removeClipboardHistoryEntry resolves only a row from the latest loaded view.
// Neither daemon history IDs nor clipboard payloads pass through the WebView.
func (a *App) removeClipboardHistoryEntry(ctx context.Context, key string, confirm func() (bool, error)) (DesktopClipboardHistoryRemoval, error) {
	var result DesktopClipboardHistoryRemoval
	unavailable := errors.New("could not confirm the saved clipboard entry was removed")
	if len(key) > 20 || !a.historyMu.TryLock() {
		return result, unavailable
	}
	defer a.historyMu.Unlock()
	id, ok := a.historyEntryIDs[key]
	if !ok {
		return result, unavailable
	}
	ok, err := confirm()
	if err != nil {
		return result, unavailable
	}
	if !ok {
		return result, nil
	}
	// Once dispatched, this view cannot retry the same deletion. Reload to
	// distinguish a stale row or lost reply from a successful removal.
	delete(a.historyEntryIDs, key)
	var reply struct {
		Deleted int `json:"deleted"`
	}
	if err := a.request(ctx, http.MethodDelete, "clipboard/history/"+id, nil, &reply); err != nil || reply.Deleted != 1 {
		return result, unavailable
	}
	return DesktopClipboardHistoryRemoval{Removed: true}, nil
}

func validDesktopHistoryID(id string) bool {
	return len(id) >= 16 && len(id) <= 80 && !strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7')
	})
}

// ClipboardHistory projects saved local metadata and excerpts, without
// reading the system clipboard or exposing record IDs, digests or payloads.
func (a *App) ClipboardHistory() (DesktopClipboardHistory, error) {
	empty := DesktopClipboardHistory{Entries: []DesktopClipboardHistoryEntry{}}
	unavailable := errors.New("saved clipboard history is unavailable")
	if !a.historyMu.TryLock() {
		return empty, unavailable
	}
	defer a.historyMu.Unlock()
	a.historyEntryIDs = nil
	var wire struct {
		Enabled *bool `json:"enabled"`
		Entries []struct {
			ID string `json:"id"`
			DesktopClipboardHistoryEntry
		} `json:"entries"`
	}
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
	a.historyEntryIDs = make(map[string]string, len(wire.Entries))
	for _, saved := range wire.Entries {
		row := saved.DesktopClipboardHistoryEntry
		row.RemovalKey = "" // Ignore any wire field with this bridge-local name.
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
		if validDesktopHistoryID(saved.ID) {
			a.historySequence++
			row.RemovalKey = strconv.FormatUint(a.historySequence, 10)
			a.historyEntryIDs[row.RemovalKey] = saved.ID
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
