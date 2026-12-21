package tui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const syncGrantMode = "Create receiving grant"

type receiverGrantDraft struct {
	peers                     []syncDraftPeer
	index                     int
	phase, name, root, notice string
}

type receiverGrantReply struct {
	id     int
	peers  []syncDraftPeer
	notice string
}

func (m screen) openReceiverGrant() (screen, tea.Cmd) {
	m.mode, m.receiverGrant = syncGrantMode, receiverGrantDraft{phase: "loading"}
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodGet, "peers", nil)
		var rows []syncDraftPeer
		unavailable := receiverGrantReply{id: id, notice: "Paired sender list unavailable."}
		if err != nil || json.Unmarshal(raw, &rows) != nil {
			return unavailable
		}

		aliases := make(map[string]bool, len(rows))
		var eligible []syncDraftPeer
		for _, row := range rows {
			if aliases[row.Name] {
				return unavailable
			}
			aliases[row.Name] = true
			pin, err := hex.DecodeString(row.Pin)
			if err == nil && len(pin) == 32 && row.Name != "" && len(row.Name) <= 100 {
				eligible = append(eligible, row)
			}
		}
		return receiverGrantReply{id: id, peers: eligible, notice: "No eligible paired sender."}
	}
}

func (m screen) confirmReceiverGrant() (screen, tea.Cmd) {
	d := m.receiverGrant
	if d.phase != "confirm" || !m.receiverGrantCanReview() ||
		d.index < 0 || d.index >= len(d.peers) || !syncDraftGrant.MatchString(d.name) ||
		!validGrantFolder(d.root) {
		return m, nil
	}
	sender := d.peers[d.index]
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.receiverGrant.phase, m.receiverGrant.notice = "working", ""
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		request := map[string]any{
			"name": d.name, "root": d.root, "peer": sender.Name,
			"require_new": true, "expected_peer_fingerprint": sender.Pin,
		}
		out, err := client.Call(c, state, http.MethodPost, "sync/grants", request)
		var saved struct {
			Name          string `json:"name"`
			Root          string `json:"root"`
			Peer          string `json:"peer"`
			Pin           string `json:"fingerprint"`
			Revision      string `json:"revision"`
			AllowDelete   bool   `json:"allow_delete"`
			AllowMetadata bool   `json:"allow_metadata"`
		}
		if err != nil || json.Unmarshal(out, &saved) != nil || saved.Name != d.name ||
			saved.Root != d.root || saved.Peer != sender.Name || saved.Pin != sender.Pin ||
			saved.Revision == "" || saved.AllowDelete || saved.AllowMetadata {
			return receiverGrantReply{id: id, notice: "Could not confirm creation. Check the grants list before retrying."}
		}
		return receiverGrantReply{id: id, notice: "Grant saved. No files were synchronized."}
	}
}

func validGrantFolder(root string) bool {
	return filepath.IsAbs(root) && filepath.Clean(root) == root && filepath.Dir(root) != root
}

func (m screen) onReceiverGrant(r receiverGrantReply) screen {
	if m.mode != syncGrantMode || m.request != r.id {
		return m
	}
	if m.receiverGrant.phase == "loading" && len(r.peers) != 0 {
		m.receiverGrant.peers, m.receiverGrant.phase = r.peers, "choose"
		return m
	}
	m.receiverGrant.phase, m.receiverGrant.notice = "result", r.notice
	return m
}

func (m screen) receiverGrantKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if key.String() == "esc" {
		m.receiverGrant = receiverGrantDraft{}
		return m.loadSyncReview()
	}
	d := &m.receiverGrant
	switch d.phase {
	case "choose":
		switch key.String() {
		case "j", "down":
			if d.index+1 < len(d.peers) {
				d.index++
			}
		case "k", "up":
			if d.index > 0 {
				d.index--
			}
		case "enter":
			if len(d.peers) != 0 {
				d.phase = "name"
			}
		}
	case "name", "root":
		field, limit := &d.name, 48
		if d.phase == "root" {
			field, limit = &d.root, 4096
		}
		switch key.Type {
		case tea.KeyEnter:
			if d.phase == "name" {
				if syncDraftGrant.MatchString(d.name) {
					d.phase, d.notice = "root", ""
				} else {
					d.notice = "Enter a new grant name using letters, digits, . - or _."
				}
			} else if validGrantFolder(d.root) {
				d.phase, d.notice = "confirm", ""
			} else {
				d.notice = "Enter an existing absolute folder, not a filesystem root."
			}
		case tea.KeyBackspace, tea.KeyCtrlH:
			if len(*field) > 0 {
				_, size := utf8.DecodeLastRuneInString(*field)
				*field = (*field)[:len(*field)-size]
			}
		case tea.KeyRunes, tea.KeySpace:
			add := key.String()
			if len(*field)+len(add) <= limit && utf8.ValidString(add) &&
				!strings.ContainsFunc(add, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
				*field += add
			}
		}
	case "confirm":
		switch key.String() {
		case "n":
			d.phase = "root"
		case "y":
			return m.confirmReceiverGrant()
		}
	}
	return m, nil
}

func (m screen) receiverGrantConfirmLines() []string {
	d := m.receiverGrant
	if d.index < 0 || d.index >= len(d.peers) {
		return nil
	}
	sender := d.peers[d.index]
	return []string{
		"Allow this sender to create or update files here?",
		"Sender: " + strconv.QuoteToASCII(sender.Name),
		"Fingerprint: " + sender.Pin,
		"Grant: " + strconv.QuoteToASCII(d.name),
		"Folder: " + strconv.QuoteToASCII(d.root),
		"Deletion and metadata changes stay off.",
	}
}

func (m screen) receiverGrantWidth() int {
	if m.width <= 0 {
		return 80
	}
	return m.width
}

// Confirmation is unavailable rather than silently clipping the chosen actor
// or destination. Confirm lines are escaped before measurement and display.
func (m screen) receiverGrantCanReview() bool {
	width, height := m.receiverGrantWidth(), m.height
	if height <= 0 {
		height = 24
	}
	lines := m.receiverGrantConfirmLines()
	if width < 30 || len(lines) == 0 {
		return false
	}
	rows := 3
	for _, item := range lines {
		rows += (len(item) + width - 1) / width
	}
	return rows <= height
}

func (m screen) receiverGrantView() string {
	d := m.receiverGrant
	var b strings.Builder
	line := func(s string) { b.WriteString(m.fit(s)); b.WriteByte('\n') }
	line(syncGrantMode)
	if d.notice != "" {
		line(d.notice)
	}
	switch d.phase {
	case "loading":
		line("Reading paired senders...")
	case "choose":
		line("Sender: " + strconv.QuoteToASCII(d.peers[d.index].Name))
		line("j/k Choose  Enter Select")
	case "name":
		line("New grant name: " + strconv.QuoteToASCII(d.name))
		line("Enter Continue")
	case "root":
		line("Existing local folder:")
		line(strconv.QuoteToASCII(d.root))
		line("Enter Review")
	case "confirm":
		if !m.receiverGrantCanReview() {
			line("Enlarge terminal to review.")
			line("n Edit")
			break
		}
		width := m.receiverGrantWidth()
		for _, item := range m.receiverGrantConfirmLines() {
			for len(item) > width {
				line(item[:width])
				item = item[width:]
			}
			line(item)
		}
		line("y Create  n Edit")
	case "working":
		line("Creating grant...")
	}
	line("esc Back")
	return b.String()
}
