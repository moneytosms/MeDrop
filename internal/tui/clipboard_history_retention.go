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

const retentionMode = "Clipboard history retention"

type historyRetention struct {
	Count int `json:"history_limit"`
	TTL   int `json:"history_ttl_seconds"`
}
type retentionState struct {
	old, next            historyRetention
	phase, input, notice string
}
type retentionReply struct {
	id     int
	value  *historyRetention
	notice string
}

func readHistoryRetention(ctx context.Context, state string) *historyRetention {
	raw, err := client.Call(ctx, state, http.MethodGet, "config", nil)
	var cfg struct {
		Clipboard historyRetention `json:"clipboard"`
	}
	if err != nil || json.Unmarshal(raw, &cfg) != nil || cfg.Clipboard.Count < 1 || cfg.Clipboard.Count > 200 ||
		cfg.Clipboard.TTL < 60 || cfg.Clipboard.TTL > 2592000 {
		return nil
	}
	return &cfg.Clipboard
}

func (m screen) openHistoryRetention() (screen, tea.Cmd) {
	m.mode = retentionMode
	m.retention = retentionState{phase: "loading"}
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return retentionReply{id: id, value: readHistoryRetention(c, state), notice: "Retention settings unavailable."}
	}
}

func (m screen) onHistoryRetention(r retentionReply) screen {
	if m.mode != retentionMode || m.request != r.id {
		return m
	}
	if m.retention.phase == "loading" && r.value != nil {
		m.retention = retentionState{old: *r.value, next: *r.value, phase: "edit"}
	} else {
		m.retention = retentionState{phase: "result", notice: r.notice}
	}
	return m
}

func (m screen) historyRetentionKey(k tea.KeyMsg) (screen, tea.Cmd) {
	r := &m.retention
	if k.Paste {
		return m, nil
	}
	switch k.Type {
	case tea.KeyCtrlC:
		if r.phase != "saving" {
			return m, tea.Quit
		}
	case tea.KeyEsc:
		if r.phase != "saving" {
			return m.loadClipboardHistory()
		}
	}
	switch r.phase {
	case "edit":
		switch k.String() {
		case "c":
			r.phase, r.input, r.notice = "count", "", ""
		case "t":
			r.phase, r.input, r.notice = "ttl", "", ""
		case "enter":
			if r.old != r.next {
				r.phase = "review"
			}
		}
	case "count", "ttl":
		switch k.Type {
		case tea.KeyBackspace, tea.KeyCtrlH:
			if len(r.input) > 0 {
				r.input = r.input[:len(r.input)-1]
			}
		case tea.KeyCtrlU:
			r.input = ""
		case tea.KeyRunes:
			if len(k.Runes) == 1 && k.Runes[0] >= '0' && k.Runes[0] <= '9' && len(r.input) < 7 {
				r.input += string(k.Runes)
			}
		case tea.KeyEnter:
			n, err := strconv.Atoi(r.input)
			if err != nil || r.phase == "count" && (n < 1 || n > 200) || r.phase == "ttl" && (n < 60 || n > 2592000) {
				r.notice = "Enter a value in the shown range."
				break
			}
			if r.phase == "count" {
				r.next.Count = n
			} else {
				r.next.TTL = n
			}
			r.phase, r.input, r.notice = "edit", "", ""
		}
	case "review":
		if k.Type != tea.KeyRunes || len(k.Runes) != 1 {
			break
		}
		if k.Runes[0] == 'n' {
			r.phase = "edit"
		}
		if k.Runes[0] == 'y' && m.retentionFits() && r.old != r.next {
			patch := map[string]int{}
			if r.old.Count != r.next.Count {
				patch["history_limit"] = r.next.Count
			}
			if r.old.TTL != r.next.TTL {
				patch["history_ttl_seconds"] = r.next.TTL
			}
			m.request++
			id, ctx, state := m.request, m.ctx, m.state
			previous := r.old
			r.phase = "saving"
			return m, func() tea.Msg {
				c, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				note := "Could not confirm retention change. Reload to check."
				// A best-effort preflight, not an atomic compare-and-set.
				before := readHistoryRetention(c, state)
				_, changingCount := patch["history_limit"]
				_, changingTTL := patch["history_ttl_seconds"]
				if before == nil || changingCount && before.Count != previous.Count || changingTTL && before.TTL != previous.TTL {
					return retentionReply{id: id, notice: "Retention changed or is unavailable. Reload to review."}
				}
				if _, err := client.Call(c, state, http.MethodPost, "config", map[string]any{"clipboard": patch}); err == nil {
					if a := readHistoryRetention(c, state); a != nil {
						count, changedCount := patch["history_limit"]
						ttl, changedTTL := patch["history_ttl_seconds"]
						if (!changedCount || a.Count == count) && (!changedTTL || a.TTL == ttl) {
							note = "Clipboard history retention updated."
						}
					}
				}
				return retentionReply{id: id, notice: note}
			}
		}
	}
	return m, nil
}

func (m screen) retentionFits() bool { return m.width >= 48 && m.height >= 8 }

func (m screen) historyRetentionView() string {
	r := m.retention
	lines := []string{retentionMode}
	switch r.phase {
	case "loading":
		lines = append(lines, "Reading local retention settings…")
	case "edit":
		lines = append(lines, fmt.Sprintf("Draft: %d entries, %d seconds", r.next.Count, r.next.TTL), "c Change count  t Change age", "Enter Review changes")
	case "count":
		lines = append(lines, "Entry count (1–200): "+r.input, r.notice, "Enter Set draft  Ctrl+U Clear")
	case "ttl":
		lines = append(lines, "Age in seconds (60–2592000): "+r.input, r.notice, "Enter Set draft  Ctrl+U Clear")
	case "review":
		if !m.retentionFits() {
			lines = append(lines, "Enlarge terminal to review.")
			break
		}
		lines = append(lines, fmt.Sprintf("Entries: %d → %d", r.old.Count, r.next.Count), fmt.Sprintf("Age (seconds): %d → %d", r.old.TTL, r.next.TTL), "Changes may remove previously saved entries.", "y Save retention   n Edit")
	case "saving":
		lines = append(lines, "Checking the saved selection…")
	case "result":
		lines = append(lines, r.notice)
	}
	if r.phase != "saving" {
		lines = append(lines, "esc Back")
	}
	for i := range lines {
		lines[i] = m.fit(lines[i])
	}
	return strings.Join(lines, "\n") + "\n"
}
