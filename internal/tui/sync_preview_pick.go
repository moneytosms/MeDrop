package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

func previewCreateBasename(s string) bool {
	if s == "" || len(s) > 240 || !utf8.ValidString(s) || strings.HasPrefix(s, ".") ||
		strings.ContainsAny(s, "/\\:\x00<>\"|?*") || strings.TrimRight(s, " .") != s ||
		len(strconv.QuoteToASCII(s)) > maxSyncDisplayName ||
		strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError }) {
		return false
	}
	base := strings.ToUpper(strings.TrimRight(strings.SplitN(s, ".", 2)[0], " ."))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		return false
	}
	return len(base) != 4 || !(strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) || base[3] < '0' || base[3] > '9'
}

func (m screen) previewCanPick() bool {
	d := m.syncDraft
	return reviewedCreateAvailable() && len(d.previewCandidates) > 0 && !d.oneCreate && !d.pausedWatch &&
		d.index >= 0 && d.index < len(d.peers) && syncDraftGrant.MatchString(d.grant) &&
		filepath.IsAbs(d.previewSource) && filepath.Clean(d.previewSource) == d.previewSource
}

func (m screen) syncPreviewPickKey(key tea.KeyMsg) screen {
	d := &m.syncDraft
	if key.Paste || !m.previewCanPick() {
		return m
	}
	switch key.String() {
	case "j", "down":
		d.previewPickIndex = min(d.previewPickIndex+1, len(d.previewCandidates)-1)
	case "k", "up":
		d.previewPickIndex = max(d.previewPickIndex-1, 0)
	}
	if key.Type != tea.KeyEnter {
		return m
	}
	candidate, ok := m.reviewablePreviewCandidate()
	if !ok {
		return m
	}
	p, grant, source := d.peers[d.index], d.grant, d.previewSource
	ctx, cancel := context.WithCancel(m.ctx)
	m.request++
	m.syncDraft = syncDraft{oneCreate: true, createName: candidate.name, phase: "confirm", grant: grant,
		source: source, peers: []syncDraftPeer{p},
		applyCreate: &applyCreateDraft{ctx: ctx, cancel: cancel, suggestedSize: &candidate.size}}
	return m
}

func (m screen) reviewablePreviewCandidate() (syncPreviewCandidate, bool) {
	d := m.syncDraft
	if !m.previewCanPick() || d.previewPickIndex < 0 || d.previewPickIndex >= len(d.previewCandidates) ||
		!m.applyCreateFits() {
		return syncPreviewCandidate{}, false
	}
	c := d.previewCandidates[d.previewPickIndex]
	label := strconv.QuoteToASCII(c.name)
	lines := (len(label) + m.width - 1) / m.width
	return c, previewCreateBasename(c.name) && lines <= m.height-7
}

func (m screen) syncPreviewPickView() string {
	d := m.syncDraft
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line("Choose a new file")
	if c, ok := m.reviewablePreviewCandidate(); ok {
		line(fmt.Sprintf("%d / %d | %d bytes", d.previewPickIndex+1, len(d.previewCandidates), c.size))
		label := strconv.QuoteToASCII(c.name)
		for len(label) > m.width {
			line(label[:m.width])
			label = label[m.width:]
		}
		line(label)
		line("Enter Review (no upload)")
	} else {
		line("Enlarge to see full name.")
	}
	line("j/k Choose  esc Back")
	return b.String()
}
