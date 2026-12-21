package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const pausedWatchDefaultInterval = 300

func (m screen) openPausedWatchDraft() (screen, tea.Cmd) {
	m, load := m.openSyncDraft()
	m.syncDraft.pausedWatch = true
	return m, load
}

func (m screen) pausedWatchReview() ([]string, bool) {
	d := m.syncDraft
	if d.index < 0 || d.index >= len(d.peers) || !validGrantFolder(d.source) ||
		!syncDraftGrant.MatchString(d.grant) {
		return nil, false
	}
	peer := d.peers[d.index]
	width, height := m.receiverGrantWidth(), m.height
	if height <= 0 {
		height = 24
	}
	if width < 30 {
		return nil, false
	}
	var rows []string
	for _, line := range []string{
		"Recipient: " + strconv.QuoteToASCII(peer.Name),
		"Fingerprint: " + peer.Pin,
		"Grant: " + strconv.QuoteToASCII(d.grant),
		"Folder: " + strconv.QuoteToASCII(d.source),
		"Runs every 5 minutes after explicit resume.",
		"Saved paused. No sync or deletion starts.",
	} {
		// These lines contain only ASCII, including escaped path/name text.
		for len(line) > width {
			rows = append(rows, line[:width])
			line = line[width:]
		}
		rows = append(rows, line)
	}
	return rows, len(rows)+3 <= height
}

func (m screen) createPausedWatch() (screen, tea.Cmd) {
	if _, canConfirm := m.pausedWatchReview(); !canConfirm || !m.syncDraft.pausedWatch || m.syncDraft.phase != "confirm" {
		return m, nil
	}
	d := m.syncDraft
	sender := d.peers[d.index]
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.syncDraft.phase, m.syncDraft.notice = "working", ""
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodPost, "sync/watches", map[string]any{
			"action": "add", "peer": sender.Name, "expected_peer_fingerprint": sender.Pin,
			"grant": d.grant, "source": d.source, "interval_seconds": pausedWatchDefaultInterval,
			"start_paused": true,
		})
		var saved struct {
			ID            string `json:"id"`
			Peer          string `json:"peer"`
			Grant         string `json:"grant"`
			Source        string `json:"source"`
			Fingerprint   string `json:"fingerprint"`
			Interval      int    `json:"interval_seconds"`
			Paused        bool   `json:"paused"`
			Delete        bool   `json:"delete"`
			PreserveTimes bool   `json:"preserve_times"`
			PreserveMode  bool   `json:"preserve_mode"`
		}
		if err != nil || json.Unmarshal(raw, &saved) != nil || saved.ID == "" || !saved.Paused ||
			saved.Peer != sender.Name || saved.Fingerprint != sender.Pin || saved.Grant != d.grant ||
			saved.Source != d.source || saved.Interval != pausedWatchDefaultInterval ||
			saved.Delete || saved.PreserveTimes || saved.PreserveMode {
			return syncDraftResult{id: id, notice: "Could not confirm creation. Check the watches list before retrying."}
		}
		return syncDraftResult{id: id, notice: "Paused watch saved. No sync started."}
	}
}
