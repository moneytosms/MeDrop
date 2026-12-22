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
	"deviceshare/internal/clipboard"
	tea "github.com/charmbracelet/bubbletea"
)

const clipboardPolicyMode = "Clipboard auto-sync"

type clipboardPolicyStatus struct {
	Enabled       *bool  `json:"auto_sync"`
	Paused        *bool  `json:"paused"`
	Peer          string `json:"peer"`
	Fingerprint   string `json:"fingerprint"`
	Eligible      *bool  `json:"target_eligible"`
	Runtime       string `json:"runtime"`
	RuntimeReason string `json:"runtime_reason,omitempty"`
	config        clipboardPolicyConfig
}

type clipboardPolicyReply struct {
	id     int
	status *clipboardPolicyStatus
	notice string
}

type clipboardPolicyViewState struct {
	status       *clipboardPolicyStatus
	notice       string
	busy         bool
	offset       int
	resume       *clipboardPolicyResumeDraft
	resumeCancel context.CancelFunc
}

func (m screen) loadClipboardPolicy(pause bool) (screen, tea.Cmd) {
	var lastConfig clipboardPolicyConfig
	if prior := m.clipboardPolicy.status; prior != nil {
		lastConfig = prior.config
	}
	m.mode, m.title, m.choices = clipboardPolicyMode, clipboardPolicyMode, nil
	m.clipboardPolicy = clipboardPolicyViewState{busy: true}
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		action := "status"
		if pause {
			action = "pause"
		}
		raw, err := client.Call(c, state, http.MethodPost, "clipboard/auto", map[string]string{"action": action})
		var s clipboardPolicyStatus
		if err != nil || json.Unmarshal(raw, &s) != nil || s.Enabled == nil || s.Paused == nil || s.Eligible == nil || s.Runtime == "" {
			notice := "Clipboard policy unavailable."
			if pause {
				notice = "Pause not confirmed. Refresh before retrying."
			}
			return clipboardPolicyReply{id: id, notice: notice}
		}
		reply := clipboardPolicyReply{id: id, status: &s}
		if !pause {
			s.config = readClipboardPolicyConfig(c, state)
		}
		if pause {
			s.config = lastConfig
			reply.notice = "Pause not confirmed. Refresh before retrying."
			if *s.Paused {
				reply.notice = "Clipboard policy paused."
			}
		}
		return reply
	}
}

type clipboardPolicyConfig struct {
	payloadLimit int
	images       *bool
	html         *bool
	fileRefs     *bool
}

// Read only the saved size preference and format flags. Missing or malformed
// fields are unavailable independently and do not replace watcher status.
func readClipboardPolicyConfig(ctx context.Context, state string) clipboardPolicyConfig {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	raw, err := client.Call(ctx, state, http.MethodGet, "config", nil)
	var config struct {
		Clipboard struct {
			MaxPayloadBytes json.RawMessage `json:"max_payload_bytes"`
			SyncImages      json.RawMessage `json:"sync_images"`
			SyncHTML        json.RawMessage `json:"sync_html"`
			SyncFileRefs    json.RawMessage `json:"sync_file_refs"`
		} `json:"clipboard"`
	}
	if err != nil || json.Unmarshal(raw, &config) != nil {
		return clipboardPolicyConfig{}
	}
	clipboardConfig := config.Clipboard
	var limit int
	if json.Unmarshal(clipboardConfig.MaxPayloadBytes, &limit) != nil || limit < 1 || limit > clipboard.MaxPNGBytes {
		limit = 0
	}
	return clipboardPolicyConfig{
		payloadLimit: limit,
		images:       clipboardPolicyBool(clipboardConfig.SyncImages),
		html:         clipboardPolicyBool(clipboardConfig.SyncHTML),
		fileRefs:     clipboardPolicyBool(clipboardConfig.SyncFileRefs),
	}
}

func clipboardPolicyBool(raw json.RawMessage) *bool {
	var value *bool
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}

func (c clipboardPolicyConfig) savedFormats() []string {
	if c.images == nil && c.html == nil && c.fileRefs == nil {
		return []string{"Saved auto formats unavailable."}
	}
	label := func(v *bool) string {
		switch {
		case v == nil:
			return "unavailable"
		case *v:
			return "on"
		default:
			return "off"
		}
	}
	return []string{"Saved auto formats:", "Images: " + label(c.images), "HTML: " + label(c.html), "File references: " + label(c.fileRefs)}
}

func clipboardPolicyBytes(n int) string {
	if n > 0 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	if n > 0 && n%(1<<10) == 0 {
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

func (m screen) clipboardPolicyKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "ctrl+c":
		if m.clipboardPolicy.resumeCancel != nil {
			m.clipboardPolicy.resumeCancel()
		}
		return m, tea.Quit
	case "esc":
		if m.clipboardPolicy.resumeCancel != nil {
			m.clipboardPolicy.resumeCancel()
		}
		m.request++
		m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
		m.clipboardPolicy = clipboardPolicyViewState{}
		return m, nil
	}
	if m.clipboardPolicy.busy {
		return m, nil
	}
	if m.clipboardPolicy.resume != nil {
		if key.Paste {
			return m, nil
		}
		if key.String() == "n" || key.String() == "enter" {
			m.clipboardPolicy.resume = nil
			return m, nil
		}
		if key.Type == tea.KeyRunes && len(key.Runes) == 1 && key.Runes[0] == 'y' && m.clipboardPolicyResumeFits() {
			return m.resumeReviewedClipboardPolicy()
		}
		return m, nil
	}
	if key.Paste {
		return m, nil
	}
	switch key.String() {
	case "j", "down", "k", "up", "pgdown", "pgup":
		rows := m.clipboardPolicyRows()
		size := m.clipboardPolicyPageSize(len(rows))
		last := max(0, len(rows)-size)
		pos := min(m.clipboardPolicy.offset, last)
		switch key.String() {
		case "j", "down":
			pos++
		case "k", "up":
			pos--
		case "pgdown":
			pos += size
		case "pgup":
			pos -= size
		}
		m.clipboardPolicy.offset = max(0, min(last, pos))
		return m, nil
	}
	if !m.clipboardPolicyControlsFit() {
		return m, nil
	}
	switch key.String() {
	case "e":
		if !key.Alt && m.width >= 42 && m.height >= 10 {
			return m.openClipboardFormats()
		}
	case "u":
		if reviewableClipboardResume(m.clipboardPolicy.status) {
			s := m.clipboardPolicy.status
			m.clipboardPolicy.resume = &clipboardPolicyResumeDraft{s.Peer, s.Fingerprint, s.Runtime}
		}
		return m, nil
	case "r":
		return m.loadClipboardPolicy(false)
	case "p":
		if s := m.clipboardPolicy.status; s != nil && *s.Enabled && !*s.Paused {
			return m.loadClipboardPolicy(true)
		}
	}
	return m, nil
}

func (m screen) clipboardPolicyRows() []string {
	var rows []string
	width := m.width
	if width <= 0 {
		width = 80
	}
	// The only remote data is QuoteToASCII escaped. All rows are ASCII.
	line := func(s string) {
		for len(s) > width {
			rows = append(rows, s[:width])
			s = s[width:]
		}
		rows = append(rows, s)
	}
	if m.clipboardPolicy.busy {
		if m.clipboardPolicy.resumeCancel != nil {
			line("Saving reviewed clipboard preference...")
		} else {
			line("Reading policy...")
		}
	}
	if m.clipboardPolicy.notice != "" {
		line(m.clipboardPolicy.notice)
	}
	if s := m.clipboardPolicy.status; s != nil {
		switch {
		case !*s.Enabled:
			line("Policy: off")
		case *s.Paused:
			line("Policy: paused")
		default:
			line("Policy: enabled")
		}
		if s.Peer != "" {
			line("Selected: " + strconv.QuoteToASCII(s.Peer))
		}
		if !*s.Eligible {
			line("No eligible target.")
		}
		switch s.Runtime {
		case "not_implemented", "unavailable":
			line("Native watcher unavailable.")
			if s.RuntimeReason == "source_provenance_unavailable" {
				line("Clipboard source cannot be verified safely.")
				line("This watcher does not read the clipboard.")
			}
		default:
			line("Native watcher status unknown.")
		}
		for _, row := range s.config.savedFormats() {
			line(row)
		}
	}
	line("Manual offers (with a compatible peer/client):")
	line("Text or literal HTML: " + clipboardPolicyBytes(clipboard.MaxTextBytes) + " max")
	line("HTTP(S) URL: 2 KiB max")
	line("File reference: name and size only, no file bytes")
	line("PNG: protocol max " + clipboardPolicyBytes(clipboard.MaxPNGBytes))
	line(fmt.Sprintf("PNG: %d px/edge, %d pixels max", clipboard.MaxPNGDimension, clipboard.MaxPNGPixels))
	if status := m.clipboardPolicy.status; status != nil && status.config.payloadLimit > 0 {
		line("Local PNG setting: " + clipboardPolicyBytes(status.config.payloadLimit) + "; peer/client may limit further")
		line("Auto text policy cap: " + clipboardPolicyBytes(min(status.config.payloadLimit, clipboard.MaxTextBytes)) + " (not watcher status)")
	} else {
		line("Local size setting unavailable.")
	}
	return rows
}

func (m screen) clipboardPolicyControlsFit() bool {
	return (m.width <= 0 || m.width >= 24) && (m.height <= 0 || m.height >= 5)
}

func (m screen) clipboardPolicyAction() string {
	s := m.clipboardPolicy.status
	if s != nil && *s.Enabled && !*s.Paused && !m.clipboardPolicy.busy {
		return "p Pause"
	}
	if !m.clipboardPolicy.busy && reviewableClipboardResume(s) {
		return "u Review saved resume"
	}
	return ""
}

func (m screen) clipboardPolicyPageSize(total int) int {
	if m.height <= 0 {
		return total
	}
	reserved := 3 // title + scroll hint + refresh/back
	if m.clipboardPolicyAction() != "" {
		reserved++
	}
	return min(total, max(0, m.height-reserved))
}

func (m screen) clipboardPolicyView() string {
	if m.clipboardPolicy.resume != nil {
		return m.clipboardPolicyResumeView()
	}
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(clipboardPolicyMode)
	if !m.clipboardPolicyControlsFit() {
		if m.height <= 0 || m.height >= 2 {
			line("Enlarge terminal")
		}
		if m.height <= 0 || m.height >= 3 {
			line("esc Back")
		}
		return b.String()
	}
	rows := m.clipboardPolicyRows()
	size := m.clipboardPolicyPageSize(len(rows))
	start := min(m.clipboardPolicy.offset, max(0, len(rows)-size))
	for _, r := range rows[start : start+size] {
		line(r)
	}
	if action := m.clipboardPolicyAction(); action != "" {
		line(action)
	}
	if size < len(rows) {
		line("j/k Scroll  PgUp/PgDn")
	}
	if m.clipboardPolicy.busy {
		line("esc Back")
	} else if m.width >= 42 && m.height >= 10 {
		line("e Edit formats/size  r Refresh  esc Back")
	} else {
		line("r Refresh  esc Back")
	}
	return b.String()
}
