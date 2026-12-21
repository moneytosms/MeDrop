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
	Eligible      *bool  `json:"target_eligible"`
	Runtime       string `json:"runtime"`
	RuntimeReason string `json:"runtime_reason,omitempty"`
	payloadLimit  int
}

type clipboardPolicyReply struct {
	id     int
	status *clipboardPolicyStatus
	notice string
}

type clipboardPolicyViewState struct {
	status *clipboardPolicyStatus
	notice string
	busy   bool
}

func (m screen) loadClipboardPolicy(pause bool) (screen, tea.Cmd) {
	var lastLimit int
	if prior := m.clipboardPolicy.status; prior != nil {
		lastLimit = prior.payloadLimit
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
			s.payloadLimit = readClipboardPolicyLimit(c, state)
		}
		if pause {
			s.payloadLimit = lastLimit
			reply.notice = "Pause not confirmed. Refresh before retrying."
			if *s.Paused {
				reply.notice = "Clipboard policy paused."
			}
		}
		return reply
	}
}

// Read only the effective daemon size preference. Older daemons, bad values,
// and an unavailable settings route must not remove the policy status.
func readClipboardPolicyLimit(ctx context.Context, state string) int {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	raw, err := client.Call(ctx, state, http.MethodGet, "config", nil)
	var config struct {
		Clipboard struct {
			MaxPayloadBytes int `json:"max_payload_bytes"`
		} `json:"clipboard"`
	}
	if err != nil || json.Unmarshal(raw, &config) != nil ||
		config.Clipboard.MaxPayloadBytes < 1 || config.Clipboard.MaxPayloadBytes > clipboard.MaxPNGBytes {
		return 0
	}
	return config.Clipboard.MaxPayloadBytes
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
		return m, tea.Quit
	case "esc":
		m.request++
		m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
		m.clipboardPolicy = clipboardPolicyViewState{}
		return m, nil
	}
	if m.clipboardPolicy.busy {
		return m, nil
	}
	switch key.String() {
	case "r":
		return m.loadClipboardPolicy(false)
	case "p":
		if s := m.clipboardPolicy.status; s != nil && *s.Enabled && !*s.Paused {
			return m.loadClipboardPolicy(true)
		}
	}
	return m, nil
}

func (m screen) clipboardPolicyView() string {
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(clipboardPolicyMode)
	if m.clipboardPolicy.busy {
		line("Reading policy...")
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
		if *s.Enabled && !*s.Paused {
			line("p Pause")
		}
	}
	line("Manual offers (with a compatible peer/client):")
	line("Text or literal HTML: " + clipboardPolicyBytes(clipboard.MaxTextBytes) + " max")
	line("HTTP(S) URL: 2 KiB max")
	line("File reference: name and size only, no file bytes")
	line("PNG: protocol max " + clipboardPolicyBytes(clipboard.MaxPNGBytes))
	line(fmt.Sprintf("PNG: %d px/edge, %d pixels max", clipboard.MaxPNGDimension, clipboard.MaxPNGPixels))
	if status := m.clipboardPolicy.status; status != nil && status.payloadLimit > 0 {
		line("Local PNG setting: " + clipboardPolicyBytes(status.payloadLimit) + "; peer/client may limit further")
		line("Auto text policy cap: " + clipboardPolicyBytes(min(status.payloadLimit, clipboard.MaxTextBytes)) + " (not watcher status)")
	} else {
		line("Local size setting unavailable.")
	}
	line("r Refresh  esc Back")
	return b.String()
}
