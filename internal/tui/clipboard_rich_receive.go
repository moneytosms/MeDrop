package tui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"
	"deviceshare/internal/clipboard"
	tea "github.com/charmbracelet/bubbletea"
)

const richReceiveMode = "Receive rich clipboard offer"

type richReceiveDraft struct {
	phase, format, path, notice, excerpt string
	peers                                []syncDraftPeer
	index                                int
	revealed                             bool
	details                              []string
	offset                               int
}
type richReceiveResult struct {
	id              int
	peers           []syncDraftPeer
	notice, excerpt string
	details         []string
}

func (m screen) openRichReceive() (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = richReceiveMode, richReceiveMode, nil
	m.target = choice{}
	m.richReceive = richReceiveDraft{phase: "loading"}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		raw, e := client.Call(c, state, http.MethodGet, "peers", nil)
		var rows []syncDraftPeer
		fail := richReceiveResult{id: id, notice: "Paired devices unavailable."}
		if e != nil || !utf8.Valid(raw) || json.Unmarshal(raw, &rows) != nil {
			return fail
		}
		seen := map[string]bool{}
		for _, p := range rows {
			_, err := hex.DecodeString(p.Pin)
			if p.Name == "" || len(p.Name) > 100 || len(p.Pin) != 64 || err != nil || strings.ToLower(p.Pin) != p.Pin || seen[p.Name] {
				return fail
			}
			seen[p.Name] = true
		}
		if len(rows) == 0 {
			fail.notice = "No paired devices."
			return fail
		}
		return richReceiveResult{id: id, peers: rows}
	}
}
func (m screen) onRichReceive(r richReceiveResult) screen {
	if m.mode != richReceiveMode || m.request != r.id {
		return m
	}
	if m.richReceive.phase == "loading" && len(r.peers) > 0 {
		m.richReceive.phase, m.richReceive.peers = "choose", r.peers
		return m
	}
	m.richReceive = richReceiveDraft{phase: "result", notice: r.notice, excerpt: r.excerpt, details: r.details}
	return m
}
func validRichSavePath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && filepath.Dir(path) != path && filepath.IsLocal(filepath.Base(path)) && !strings.ContainsAny(path, "\x00\r\n") && !(runtime.GOOS == "windows" && strings.HasPrefix(path, `\\`))
}
func (m screen) richReceiveReviewRows() ([]string, bool) {
	d := m.richReceive
	if d.index < 0 || d.index >= len(d.peers) || m.width < 42 || m.height < 12 {
		return nil, false
	}
	p := d.peers[d.index]
	values := []string{"From: " + strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Pin, "Receives the CURRENT one-time offer, not a checked generation.", "It may have changed; this accepts the format or literal text."}
	switch d.format {
	case "png":
		if !validRichSavePath(d.path) {
			return nil, false
		}
		values = append(values, "PNG or text offer.", "Save PNG only to new file: "+strconv.QuoteToASCII(d.path), "A text alternative is not saved. No existing file replaced.")
	case "file-ref":
		values = append(values, "File reference or text offer.", "Reference is metadata only. No file request or transfer.")
	default:
		return nil, false
	}
	values = append(values, "Pull may consume the offer even if a save cannot be confirmed.", "Local history applies. No system clipboard write.", "y Receive once  n Back (default No)")
	rows := []string{}
	for _, s := range values {
		for len(s) > m.width-2 {
			rows = append(rows, s[:m.width-2])
			s = s[m.width-2:]
		}
		rows = append(rows, s)
	}
	return rows, len(rows)+4 <= m.height
}
func (m screen) submitRichReceive() (screen, tea.Cmd) {
	d := m.richReceive
	p := d.peers[d.index]
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.richReceive.phase = "working"
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		fail := richReceiveResult{id: id, notice: "Receipt not confirmed. The offer may have been consumed; check before retrying."}
		if d.format == "file-ref" {
			got, e := client.PullClipboardAllowFileRefForPin(c, state, p.Name, p.Pin)
			if e != nil {
				return fail
			}
			if got.FileRef != nil {
				return richReceiveResult{id: id, notice: "Received metadata only. No file transferred.", details: []string{"Basename: " + strconv.QuoteToASCII(got.FileRef.Name), fmt.Sprintf("Advertised file bytes: %d", got.FileRef.SizeBytes)}}
			}
			return richTextResult(id, got.Metadata, got.Text)
		}
		if d.format == "png" {
			got, text, e := client.PullClipboardPNGForPin(c, state, p.Name, p.Pin, d.path)
			if e != nil {
				if errors.Is(e, client.ErrClipboardPNGPreflight) {
					return richReceiveResult{id: id, notice: "Destination unavailable. No offer requested."}
				}
				return fail
			}
			if text != nil {
				var v struct {
					clipboard.Metadata
					Text string `json:"text"`
				}
				if json.Unmarshal(text, &v) != nil || !v.Metadata.Verify(v.Text) {
					return fail
				}
				return richTextResult(id, v.Metadata, v.Text)
			}
			if got.Destination != d.path || got.Format != "png" || got.Size < 1 {
				return fail
			}
			return richReceiveResult{id: id, notice: "Verified PNG saved without overwrite.", details: []string{"Destination: " + strconv.QuoteToASCII(got.Destination), fmt.Sprintf("PNG: %d x %d pixels, %d bytes", got.Width, got.Height, got.Size), "SHA-256: " + got.Digest}}
		}
		return fail
	}
}
func richTextResult(id int, meta clipboard.Metadata, text string) richReceiveResult {
	format := meta.Format
	if format == "" {
		format = "text"
	}
	return richReceiveResult{id: id, notice: "Received literal text alternative. No file saved.", details: []string{fmt.Sprintf("Format: %s, %d bytes", format, len(text))}, excerpt: clipboardTerminalExcerpt(text)}
}
func (m screen) richReceiveKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.richReceive
	if k.Alt || k.Paste && d.phase != "path" {
		return m, nil
	}
	if !k.Paste {
		switch k.String() {
		case "ctrl+c":
			m.richReceive = richReceiveDraft{}
			return m, tea.Quit
		case "esc":
			if d.phase == "working" {
				return m, nil
			}
			m.request++
			m.richReceive = richReceiveDraft{}
			m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
			return m, nil
		}
	}
	switch d.phase {
	case "choose":
		switch k.String() {
		case "j", "down":
			if d.index+1 < len(d.peers) {
				d.index++
			}
		case "k", "up":
			if d.index > 0 {
				d.index--
			}
		case "enter":
			if len(d.peers) > 0 {
				d.phase = "format"
			}
		}
	case "format":
		switch k.String() {
		case "1":
			d.format, d.phase = "file-ref", "review"
		case "2":
			d.format, d.phase = "png", "path"
		}
	case "path":
		switch k.Type {
		case tea.KeyEnter:
			if !k.Paste {
				if !validRichSavePath(d.path) {
					d.notice = "Enter a clean absolute local destination filename."
				} else {
					d.phase, d.notice = "review", ""
				}
			}
		case tea.KeyCtrlU:
			d.path = ""
		case tea.KeyBackspace:
			if len(d.path) > 0 {
				_, n := utf8.DecodeLastRuneInString(d.path)
				d.path = d.path[:len(d.path)-n]
			}
		case tea.KeyRunes, tea.KeySpace:
			s := string(k.Runes)
			if k.Type == tea.KeySpace {
				s = " "
			}
			if len(d.path)+len(s) <= 4096 && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n") {
				d.path += s
				d.notice = ""
			} else {
				d.path = ""
				d.notice = "Invalid or oversized path cleared."
			}
		}
	case "review":
		if k.String() == "n" || k.String() == "enter" {
			if d.format == "png" {
				d.phase = "path"
			} else {
				d.phase = "format"
			}
			return m, nil
		}
		if k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] == 'y' {
			if _, ok := m.richReceiveReviewRows(); ok {
				return m.submitRichReceive()
			}
		}
	case "result":
		switch k.String() {
		case "p":
			if d.excerpt != "" {
				d.revealed = !d.revealed
				d.offset = 0
			}
		case "j", "down":
			d.offset++
		case "k", "up":
			d.offset = max(0, d.offset-1)
		}
	}
	return m, nil
}
func (m screen) richReceiveView() string {
	d := m.richReceive
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(richReceiveMode)
	if d.notice != "" {
		line(d.notice)
	}
	switch d.phase {
	case "loading":
		line("Reading paired devices…")
	case "choose":
		line("From: " + strconv.QuoteToASCII(d.peers[d.index].Name))
		line("j/k Choose  Enter Select")
	case "format":
		line("1 File reference or text (metadata only)")
		line("2 PNG or text (save PNG to new file)")
	case "path":
		line("Absolute new local PNG destination:")
		line(strconv.QuoteToASCII(d.path))
		line("Enter Review  Ctrl+U Clear")
	case "review":
		rows, ok := m.richReceiveReviewRows()
		if !ok {
			line("Enlarge terminal to review the full identity and destination.")
		} else {
			for _, r := range rows {
				line(r)
			}
		}
	case "working":
		line("Receiving once…")
		return b.String()
	case "result":
		values := append([]string(nil), d.details...)
		if d.revealed {
			values = append(values, d.excerpt)
		}
		width := max(1, m.width-2)
		var rows []string
		for _, s := range values {
			for len(s) > width {
				rows = append(rows, s[:width])
				s = s[width:]
			}
			rows = append(rows, s)
		}
		height := max(1, m.height-6)
		start := min(d.offset, max(0, len(rows)-height))
		for _, r := range rows[start:min(len(rows), start+height)] {
			line(r)
		}
		if d.excerpt != "" {
			if d.revealed {
				line("p Hide escaped preview")
			} else {
				line("p Reveal short escaped preview")
			}
		}
		if len(rows) > height {
			line("j/k Scroll")
		}
	}
	line("Esc Close and forget preview")
	return b.String()
}
