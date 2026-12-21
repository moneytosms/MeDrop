package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

type receivingPeerReview struct {
	active bool
	offset int
	lines  []string
}

func (m screen) openReceivingPeerReview() (screen, tea.Cmd) {
	m.request++
	m.settings.peerReview = receivingPeerReview{active: true, lines: []string{"Reading peer folders..."}}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		return settingsReply{id: id, peerReview: readReceivingPeerReview(ctx, state)}
	}
}

func readReceivingPeerReview(ctx context.Context, state string) []string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	read := func(route string, out any) bool {
		b, err := client.Call(ctx, state, http.MethodGet, route, nil)
		return err == nil && json.Unmarshal(b, out) == nil
	}
	var cfg struct {
		Receiving struct {
			DefaultDir *string `json:"default_dir"`
		} `json:"receiving"`
		PerPeer map[string]*struct {
			Dir string `json:"receiving_dir"`
		} `json:"per_peer"`
	}
	unavailable := []string{"Receiving folder settings unavailable."}
	if !read("config", &cfg) || cfg.Receiving.DefaultDir == nil || cfg.PerPeer == nil {
		return unavailable
	}
	names := make(map[string]bool, len(cfg.PerPeer))
	for name, override := range cfg.PerPeer {
		if name == "" || override == nil {
			return unavailable
		}
		names[name] = false
	}
	var peers []struct {
		Name string `json:"name"`
	}
	peersOK := read("peers", &peers)
	if peersOK {
		for _, p := range peers {
			if p.Name == "" {
				peersOK = false
				break
			}
		}
	}
	if peersOK {
		for _, p := range peers {
			names[p.Name] = true
		}
	}
	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)
	folder := func(dir string) string {
		if dir == "" {
			return "Daemon-managed inbox"
		}
		return strconv.QuoteToASCII(dir)
	}
	lines := []string{"Default: " + folder(*cfg.Receiving.DefaultDir)}
	if !peersOK {
		lines = append(lines, "Paired-device list unavailable; showing saved settings.")
	}
	if len(ordered) == 0 {
		return append(lines, "No device-specific folders to show.")
	}
	for _, name := range ordered {
		lines = append(lines, "", strconv.QuoteToASCII(name))
		if peersOK && !names[name] {
			lines = append(lines, "  Not currently paired")
		}
		if override := cfg.PerPeer[name]; override != nil && override.Dir != "" {
			lines = append(lines, "  Override: "+folder(override.Dir))
		} else {
			lines = append(lines, "  Inherits: "+folder(*cfg.Receiving.DefaultDir))
		}
	}
	return lines
}

func (m screen) receivingPeerReviewRows() []string {
	width := m.width
	if width <= 0 {
		width = 80
	}
	var rows []string
	// Paths and aliases have already been rendered as escaped ASCII literals.
	for _, line := range m.settings.peerReview.lines {
		for len(line) > width {
			rows = append(rows, line[:width])
			line = line[width:]
		}
		rows = append(rows, line)
	}
	return rows
}

func (m screen) receivingPeerReviewHeight() int {
	if m.height > 0 {
		return max(1, m.height-4)
	}
	return 14
}

func (m screen) receivingPeerReviewKey(key tea.KeyMsg) (screen, tea.Cmd) {
	review := &m.settings.peerReview
	switch key.String() {
	case "esc":
		m.request++
		*review = receivingPeerReview{}
	case "r":
		return m.openReceivingPeerReview()
	case "e":
		if !key.Paste {
			return m.openPeerFolderEdit()
		}
	case "j", "down", "k", "up":
		last := max(0, len(m.receivingPeerReviewRows())-m.receivingPeerReviewHeight())
		offset := min(review.offset, last)
		if key.String() == "j" || key.String() == "down" {
			review.offset = min(offset+1, last)
		} else {
			review.offset = max(0, offset-1)
		}
	}
	return m, nil
}

func (m screen) receivingPeerReviewView() string {
	rows := m.receivingPeerReviewRows()
	n := m.receivingPeerReviewHeight()
	start := min(m.settings.peerReview.offset, max(0, len(rows)-n))
	var b strings.Builder
	fmt.Fprintln(&b, m.fit("Settings / Peer folders"))
	for _, row := range rows[start:min(len(rows), start+n)] {
		fmt.Fprintln(&b, row)
	}
	fmt.Fprintln(&b, m.fit("j/k Scroll  r Refresh  e Edit"))
	fmt.Fprintln(&b, m.fit("esc Back"))
	return b.String()
}
