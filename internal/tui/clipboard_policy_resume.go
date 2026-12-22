package tui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

type clipboardPolicyResumeDraft struct{ peer, fingerprint, runtime string }

func reviewableClipboardResume(s *clipboardPolicyStatus) bool {
	if s == nil || s.Enabled == nil || !*s.Enabled || s.Paused == nil || !*s.Paused || s.Eligible == nil || !*s.Eligible ||
		s.Peer == "" || !utf8.ValidString(s.Peer) || len(s.Peer) > 100 || len(s.Fingerprint) != 64 || strings.ToLower(s.Fingerprint) != s.Fingerprint {
		return false
	}
	_, err := hex.DecodeString(s.Fingerprint)
	return err == nil
}

func (m screen) clipboardPolicyResumeRows() []string {
	d := m.clipboardPolicy.resume
	if d == nil || m.width < 42 {
		return nil
	}
	width := m.width - 2
	rows := []string{}
	lines := []string{"Review saved clipboard resume", "", "Saved target: " + strconv.QuoteToASCII(d.peer), "Fingerprint: " + d.fingerprint,
		"", "Updates the saved preference only.", "No target, clipboard or permission changes."}
	if d.runtime == "unavailable" || d.runtime == "not_implemented" {
		lines = append(lines, "Native watcher remains unavailable.")
	} else {
		lines = append(lines, "This does not start a native watcher.")
	}
	lines = append(lines, "y Save resume   n Cancel   Esc Back")
	for _, line := range lines {
		for len(line) > width {
			rows = append(rows, line[:width])
			line = line[width:]
		}
		rows = append(rows, line)
	}
	return rows
}

func (m screen) clipboardPolicyResumeFits() bool {
	rows := m.clipboardPolicyResumeRows()
	return len(rows) > 0 && len(rows)+1 <= m.height
}

func (m screen) clipboardPolicyResumeView() string {
	if !m.clipboardPolicyResumeFits() {
		prompt := m.fit("Enlarge terminal to review the target.") + "\n"
		if m.height == 1 {
			return prompt
		}
		return prompt + m.fit("n Cancel   Esc Back") + "\n"
	}
	return strings.Join(m.clipboardPolicyResumeRows(), "\n") + "\n"
}

func (m screen) resumeReviewedClipboardPolicy() (screen, tea.Cmd) {
	d := *m.clipboardPolicy.resume
	config := m.clipboardPolicy.status.config
	m.request++
	id, state := m.request, m.state
	ctx, cancel := context.WithCancel(m.ctx)
	m.clipboardPolicy = clipboardPolicyViewState{busy: true, resumeCancel: cancel}
	return m, func() tea.Msg {
		defer cancel()
		c, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		raw, err := client.Call(c, state, http.MethodPost, "clipboard/auto", map[string]string{
			"action": "resume-reviewed", "peer": d.peer, "fingerprint": d.fingerprint,
		})
		var s clipboardPolicyStatus
		if err != nil || json.Unmarshal(raw, &s) != nil || s.Enabled == nil || !*s.Enabled || s.Paused == nil || *s.Paused ||
			s.Eligible == nil || !*s.Eligible || s.Peer != d.peer || s.Fingerprint != d.fingerprint || s.Runtime == "" {
			return clipboardPolicyReply{id: id, notice: "Saved resume not confirmed. Refresh before retrying."}
		}
		s.config = config
		out := "Saved resume preference updated."
		if s.Runtime == "unavailable" || s.Runtime == "not_implemented" {
			out = "Saved preference updated; native watcher remains unavailable."
		}
		return clipboardPolicyReply{id: id, status: &s, notice: out}
	}
}
