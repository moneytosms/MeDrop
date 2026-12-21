package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const clipboardHistorySettingMode = "Clipboard history setting"

type clipboardHistorySettingState struct {
	value          *bool
	busy, reviewed bool
	notice         string
}

type clipboardHistorySettingReply struct {
	id     int
	value  *bool
	notice string
}

func historySetting(ctx context.Context, state string) *bool {
	b, err := client.Call(ctx, state, http.MethodGet, "config", nil)
	var config struct {
		Clipboard struct {
			Enabled *bool `json:"history_enabled"`
		} `json:"clipboard"`
	}
	if err != nil || json.Unmarshal(b, &config) != nil {
		return nil
	}
	return config.Clipboard.Enabled
}

func (m screen) openHistorySetting() (screen, tea.Cmd) {
	m.mode = clipboardHistorySettingMode
	m.historySetting = clipboardHistorySettingState{busy: true}
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		value := historySetting(c, state)
		if value == nil {
			return clipboardHistorySettingReply{id: id, notice: "History setting unavailable."}
		}
		return clipboardHistorySettingReply{id: id, value: value}
	}
}

func (m screen) onHistorySetting(r clipboardHistorySettingReply) screen {
	if m.mode != clipboardHistorySettingMode || r.id != m.request {
		return m
	}
	m.historySetting = clipboardHistorySettingState{value: r.value, reviewed: true, notice: r.notice}
	return m
}

func (m screen) historySettingKey(key tea.KeyMsg) (screen, tea.Cmd) {
	switch key.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "n", "esc":
		if !m.historySetting.busy {
			return m.loadClipboardHistory()
		}
		return m, nil
	case "y":
		s := m.historySetting
		if s.busy || s.value == nil || s.notice != "" || !m.canReviewHistorySetting() {
			return m, nil
		}
		desired := !*s.value
		m.request++
		id, ctx, state := m.request, m.ctx, m.state
		m.historySetting.busy = true
		return m, func() tea.Msg {
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			body := map[string]any{"clipboard": map[string]bool{"history_enabled": desired}}
			if _, err := client.Call(c, state, http.MethodPost, "config", body); err != nil {
				return clipboardHistorySettingReply{id: id, notice: "Could not confirm change. Refresh first."}
			}
			if actual := historySetting(c, state); actual != nil && *actual == desired {
				note := "Clipboard history is now off."
				if desired {
					note = "Clipboard history is now on."
				}
				return clipboardHistorySettingReply{id: id, value: actual, notice: note}
			}
			return clipboardHistorySettingReply{id: id, notice: "Could not confirm change. Refresh first."}
		}
	}
	return m, nil
}

func (m screen) canReviewHistorySetting() bool {
	return (m.width <= 0 || m.width >= 42) && (m.height <= 0 || m.height >= 8)
}

func (m screen) historySettingView() string {
	s := m.historySetting
	lines := []string{clipboardHistorySettingMode}
	switch {
	case s.busy:
		if s.reviewed {
			lines = append(lines, "Checking the saved setting...")
		} else {
			lines = append(lines, "Reading the local setting...")
		}
	case s.notice != "":
		lines = append(lines, s.notice, "esc Back")
	case s.value != nil:
		if !m.canReviewHistorySetting() {
			lines = append(lines, "Enlarge the terminal to review.", "esc Back")
			break
		}
		if *s.value {
			lines = append(lines, "Clipboard history is on.", "Stop saving and hide clipboard history?", "Stored entries may be removed by cleanup.", "y Turn off   n / esc Cancel")
		} else {
			lines = append(lines, "Clipboard history is off.", "Save future manually pulled content?", "Stored history can contain private text.", "y Turn on   n / esc Cancel")
		}
	}
	for i := range lines {
		lines[i] = m.fit(lines[i])
	}
	return strings.Join(lines, "\n") + "\n"
}
