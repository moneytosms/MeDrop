package tui

import (
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	syncPreviewUnavailable = "Preview unavailable. Check the sender folder, recipient and grant."
	maxSyncPreviewRows     = 128
	maxSyncPreviewFiles    = 4096
	maxSyncPreviewPath     = 1024
	maxSyncDisplayName     = 300
)

type syncPreviewCandidate struct {
	name string
	size int64
}

func decodeSyncPreview(raw []byte) (lines []string, notice string, candidates []syncPreviewCandidate) {
	var result struct {
		Files []struct {
			Path   string `json:"path"`
			Status string `json:"status"`
			Bytes  *int64 `json:"bytes"`
		} `json:"files"`
		Bytes   int64    `json:"bytes"`
		Deleted []string `json:"deleted"`
		Error   string   `json:"error"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Error != "" || result.Files == nil ||
		len(result.Files) > maxSyncPreviewFiles || result.Bytes < 0 || len(result.Deleted) != 0 {
		return nil, syncPreviewUnavailable, nil
	}
	if len(result.Files) == 0 {
		return nil, "No eligible local files.", nil
	}
	counts := map[string]int{}
	rows := make([]string, 0, min(len(result.Files), maxSyncPreviewRows))
	pathCount := make(map[string]int)
	for _, row := range result.Files {
		if previewCreateBasename(row.Path) {
			pathCount[row.Path]++
		}
	}
	for _, row := range result.Files {
		size := int64(0)
		if row.Bytes != nil {
			size = *row.Bytes
		}
		if size < 0 || row.Status != "create" && row.Status != "update" && row.Status != "unchanged" {
			return nil, syncPreviewUnavailable, nil
		}
		counts[row.Status]++
		if len(rows) < maxSyncPreviewRows {
			rows = append(rows, fmt.Sprintf("%s | %d bytes | %s", row.Status, size, syncPreviewName(row.Path)))
			if row.Status == "create" && row.Bytes != nil && size <= client.MaxReviewedCreateBytes &&
				previewCreateBasename(row.Path) && pathCount[row.Path] == 1 {
				candidates = append(candidates, syncPreviewCandidate{name: row.Path, size: size})
			}
		}
	}
	lines = []string{
		fmt.Sprintf("Create %d, update %d, unchanged %d.", counts["create"], counts["update"], counts["unchanged"]),
		fmt.Sprintf("Full-file estimate: %d bytes.", result.Bytes),
		"No files sent or deleted.",
	}
	if hidden := len(result.Files) - len(rows); hidden > 0 {
		lines = append(lines, fmt.Sprintf("Showing first %d files; %d more not shown.", len(rows), hidden))
	}
	lines = append(lines, "Status | estimated bytes | relative path")
	return append(lines, rows...), "", candidates
}

func syncPreviewName(s string) string {
	// A result is metadata, not a filesystem path to open. Hide missing or
	// non-relative values, even when old daemons still return valid totals.
	if len(s) == 0 || len(s) > maxSyncPreviewPath || path.IsAbs(s) ||
		s == "." || s == ".." || strings.HasPrefix(s, "../") || path.Clean(s) != s || strings.ContainsAny(s, "\\:\x00") {
		return "[name unavailable]"
	}
	q := strconv.QuoteToASCII(s)
	if len(q) <= maxSyncDisplayName {
		return q
	}
	// Shorten before quoting so the rendered prefix is a complete escaped
	// string, never a raw control byte or a partially spelled escape sequence.
	end := 0
	for i := 0; i < len(s); {
		_, n := utf8.DecodeRuneInString(s[i:])
		i += n
		if len(strconv.QuoteToASCII(s[:i])) > maxSyncDisplayName {
			break
		}
		end = i
	}
	return strconv.QuoteToASCII(s[:end]) + " [name truncated]"
}

func (m screen) syncPreviewWrapped() []string {
	width := m.width
	if width <= 0 {
		width = 80
	}
	var rows []string
	for _, line := range m.syncDraft.previewLines {
		for len(line) > width {
			rows = append(rows, line[:width])
			line = line[width:]
		}
		rows = append(rows, line)
	}
	return rows
}

func (m screen) syncPreviewHeight() int {
	if m.height <= 0 {
		return 18
	}
	height := m.height - 4
	if m.previewCanPick() && m.applyCreateFits() {
		height--
	}
	if m.previewCanBatch() {
		height--
	}
	return max(0, height)
}

func (m screen) syncPreviewScroll(key tea.KeyMsg) screen {
	if key.Paste || len(m.syncDraft.previewLines) == 0 {
		return m
	}
	switch key.String() {
	case "j", "down", "k", "up", "pgdown", "pgup":
	default:
		return m
	}
	rows, step := m.syncPreviewWrapped(), max(1, m.syncPreviewHeight())
	delta := 1
	switch key.String() {
	case "k", "up":
		delta = -1
	case "pgdown":
		delta = step
	case "pgup":
		delta = -step
	}
	last := max(0, len(rows)-step)
	m.syncDraft.previewPage = min(max(m.syncDraft.previewPage+delta, 0), last)
	return m
}

func (m screen) syncPreviewView() string {
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(syncDraftMode)
	if height := m.syncPreviewHeight(); height > 0 {
		rows := m.syncPreviewWrapped()
		start := min(m.syncDraft.previewPage, max(0, len(rows)-height))
		for _, row := range rows[start:min(len(rows), start+height)] {
			line(row)
		}
		if len(rows) > height {
			line("j/k Scroll  PgUp/PgDn")
		}
	} else if m.height > 2 {
		line("Enlarge to review.")
	}
	if m.previewCanPick() && m.applyCreateFits() {
		line("p Pick a new file")
	}
	if m.height != 1 {
		if m.previewCanBatch() {
			line("B Pick multiple new files")
		}
		line("esc Back")
	}
	return b.String()
}
