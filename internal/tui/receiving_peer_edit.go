package tui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

type peerFolderEntry struct {
	Dir string `json:"receiving_dir"`
	Pin string `json:"peer_fingerprint"`
}
type peerFolderConfig struct {
	Receiving struct {
		DefaultDir *string `json:"default_dir"`
	} `json:"receiving"`
	PerPeer map[string]*peerFolderEntry `json:"per_peer"`
}
type peerFolderRow struct {
	Alias, Pin, Old string
	Blocked         bool
}
type peerFolderEditor struct {
	phase, path, notice, defaultDir string
	rows                            []peerFolderRow
	index, offset                   int
}
type peerFolderReply struct {
	rows               []peerFolderRow
	notice, defaultDir string
}

func (m screen) openPeerFolderEdit() (screen, tea.Cmd) {
	m.request++
	m.settings.peerEdit = peerFolderEditor{phase: "loading"}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		fail := settingsReply{id: id, peerEdit: &peerFolderReply{notice: "Could not read current peer folder settings."}}
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		var cfg peerFolderConfig
		raw, err := client.Call(c, state, http.MethodGet, "config", nil)
		if err != nil || json.Unmarshal(raw, &cfg) != nil || cfg.PerPeer == nil || cfg.Receiving.DefaultDir == nil || !validDirDraft(*cfg.Receiving.DefaultDir) {
			return fail
		}
		var peers []struct {
			Alias string `json:"name"`
			Pin   string `json:"fingerprint"`
		}
		raw, err = client.Call(c, state, http.MethodGet, "peers", nil)
		if err != nil || json.Unmarshal(raw, &peers) != nil || peers == nil {
			return fail
		}
		rows := make([]peerFolderRow, 0, len(peers))
		seen := make(map[string]bool, len(peers))
		for _, p := range peers {
			_, bad := hex.DecodeString(p.Pin)
			if p.Alias == "" || len(p.Alias) > 100 || seen[p.Alias] || len(p.Pin) != 64 || p.Pin != strings.ToLower(p.Pin) || bad != nil {
				return fail
			}
			seen[p.Alias] = true
			row := peerFolderRow{Alias: p.Alias, Pin: p.Pin}
			if old, exists := cfg.PerPeer[p.Alias]; exists {
				if old == nil {
					return fail
				}
				row.Old = old.Dir
				row.Blocked = old.Pin != "" && old.Pin != p.Pin || !validDirDraft(old.Dir)
			}
			rows = append(rows, row)
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].Alias < rows[j].Alias })
		return settingsReply{id: id, peerEdit: &peerFolderReply{rows: rows, defaultDir: *cfg.Receiving.DefaultDir}}
	}
}

func (m screen) submitPeerFolder() (screen, tea.Cmd) {
	e := m.settings.peerEdit
	if e.phase != "confirm" || e.index < 0 || e.index >= len(e.rows) || !validDirDraft(e.path) {
		return m, nil
	}
	row, path := e.rows[e.index], e.path
	if row.Blocked || row.Old == path {
		return m, nil
	}
	m.request++
	m.settings.peerEdit.phase = "working"
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		patch := map[string]any{"per_peer": map[string]any{row.Alias: map[string]string{"expected_peer_fingerprint": row.Pin, "expected_receiving_dir": row.Old, "receiving_dir": path}}}
		raw, err := client.Call(c, state, http.MethodPost, "config", patch)
		notice := "Folder change not confirmed. Refresh before retrying."
		var cfg peerFolderConfig
		if err == nil && json.Unmarshal(raw, &cfg) == nil && cfg.PerPeer != nil {
			v, present := cfg.PerPeer[row.Alias]
			if path == "" && !present {
				notice = "Override removed. This device uses receiving defaults."
			} else if path != "" && present && v != nil && v.Dir == path && v.Pin == row.Pin {
				notice = "Receiving folder saved for the selected device."
			}
		}
		return settingsReply{id: id, peerEdit: &peerFolderReply{notice: notice}}
	}
}

func (m screen) onPeerFolderReply(r *peerFolderReply) screen {
	e := &m.settings.peerEdit
	switch e.phase {
	case "loading":
		if r.rows != nil {
			*e = peerFolderEditor{phase: "choose", rows: r.rows, defaultDir: r.defaultDir}
		} else {
			*e = peerFolderEditor{phase: "result", notice: r.notice}
		}
	case "working":
		*e = peerFolderEditor{phase: "result", notice: r.notice}
	}
	return m
}

func (m screen) peerFolderKey(key tea.KeyMsg) (screen, tea.Cmd) {
	e := &m.settings.peerEdit
	if e.phase == "working" {
		return m, nil
	}
	if key.Type == tea.KeyEsc {
		if e.phase == "path" || e.phase == "confirm" {
			e.phase, e.path, e.notice, e.offset = "choose", "", "", 0
			return m, nil
		}
		m.request++
		*e = peerFolderEditor{}
		return m.openReceivingPeerReview()
	}
	// Only direct keystrokes navigate or confirm, not a terminal paste.
	action := key.String()
	if key.Paste && e.phase != "path" {
		return m, nil
	}
	switch e.phase {
	case "choose":
		switch action {
		case "up", "k":
			e.index = max(0, e.index-1)
		case "down", "j":
			e.index = min(max(0, len(e.rows)-1), e.index+1)
		case "enter":
			if e.index < len(e.rows) && !e.rows[e.index].Blocked {
				e.phase, e.path, e.notice = "path", e.rows[e.index].Old, ""
			}
		}
	case "path":
		switch key.Type {
		case tea.KeyCtrlU:
			e.path = ""
		case tea.KeyBackspace, tea.KeyCtrlH:
			if _, size := utf8.DecodeLastRuneInString(e.path); size > 0 {
				e.path = e.path[:len(e.path)-size]
			}
		case tea.KeyEnter:
			if key.Paste {
				return m, nil
			}
			if !validDirDraft(e.path) {
				e.notice = "Use a clean absolute folder path."
				return m, nil
			}
			if e.path == e.rows[e.index].Old {
				e.notice = "No change to save."
				return m, nil
			}
			e.phase, e.notice, e.offset = "confirm", "", 0
		case tea.KeyRunes, tea.KeySpace:
			input := string(key.Runes)
			if key.Type == tea.KeySpace {
				input = " "
			}
			if utf8.ValidString(input) && len(e.path)+len(input) <= 4096 && !strings.ContainsFunc(input, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
				e.path += input
			}
		}
	case "confirm":
		last := max(0, len(m.peerFolderConfirmation())-m.peerFolderHeight())
		step := 1
		if action == "pgdown" || action == "pgup" {
			step = m.peerFolderHeight()
		}
		switch action {
		case "up", "k", "pgup":
			e.offset = max(0, min(e.offset, last)-step)
		case "down", "j", "pgdown":
			e.offset = min(last, e.offset+step)
		case "n":
			e.phase, e.notice, e.offset = "path", "", 0
		case "y":
			if e.offset >= last && key.Type == tea.KeyRunes && len(key.Runes) == 1 && key.Runes[0] == 'y' {
				return m.submitPeerFolder()
			}
		}
	}
	return m, nil
}

func (m screen) peerFolderHeight() int {
	if m.height > 0 {
		return max(1, m.height-5)
	}
	return 14
}
func (m screen) peerFolderConfirmation() []string {
	e := m.settings.peerEdit
	row := e.rows[e.index]
	formatted := func(path string) string {
		if path != "" {
			return strconv.QuoteToASCII(path)
		}
		if e.defaultDir != "" {
			return "Inherit " + strconv.QuoteToASCII(e.defaultDir)
		}
		return "Use daemon inbox"
	}
	width := m.width
	if width <= 0 {
		width = 80
	}
	var rows []string
	for _, line := range []string{"Device: " + strconv.QuoteToASCII(row.Alias), "Fingerprint: " + row.Pin, "Current: " + formatted(row.Old), "New: " + formatted(e.path), "Applies to future incoming files.", "Existing files stay in place.", "Overwrite policy stays unchanged."} {
		for len(line) > width {
			rows = append(rows, line[:width])
			line = line[width:]
		}
		rows = append(rows, line)
	}
	return rows
}
func (m screen) peerFolderView() string {
	e := m.settings.peerEdit
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line("Settings / Edit peer folder")
	switch e.phase {
	case "loading":
		line("Reading current device identities...")
	case "working":
		line("Saving guarded folder change...")
	case "result":
		line(e.notice)
		line("esc Back")
	case "choose":
		if len(e.rows) == 0 {
			line("No paired devices.")
		}
		count := m.peerFolderHeight()
		first := max(0, e.index-count+1)
		for i, row := range e.rows[first:min(len(e.rows), first+count)] {
			prefix := "  "
			if i+first == e.index {
				prefix = "> "
			}
			if row.Blocked {
				prefix += "Read only: "
			}
			line(prefix + strconv.QuoteToASCII(row.Alias))
		}
		line("j/k Select  enter Edit")
		line("esc Back")
	case "path":
		line("New receiving folder")
		line("Choose an existing folder.")
		line("Empty clears the override.")
		quoted := strconv.QuoteToASCII(e.path)
		if n := m.width - 5; n > 0 && len(quoted) > n {
			quoted = "..." + quoted[len(quoted)-n:]
		}
		line("> " + quoted)
		if e.notice != "" {
			line(e.notice)
		}
		line("enter Review  ctrl+u Clear")
		line("esc Cancel")
	case "confirm":
		rows := m.peerFolderConfirmation()
		count := m.peerFolderHeight()
		last := max(0, len(rows)-count)
		start := min(e.offset, last)
		for _, row := range rows[start:min(len(rows), start+count)] {
			line(row)
		}
		if start < last {
			line("j/k Scroll to confirm")
		} else {
			line("y Save  n Edit")
		}
		line("esc Cancel")
	}
	return b.String()
}
