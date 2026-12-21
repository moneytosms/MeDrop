package tui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const grantRevokeMode = "Revoke receiving grant"

type currentGrant struct {
	Name     string `json:"name"`
	Peer     string `json:"peer"`
	Root     string `json:"root"`
	Pin      string `json:"fingerprint"`
	Revision string `json:"revision"`
}

type grantRevokeState struct {
	items         []currentGrant
	index         int
	phase, notice string
}

type grantRevokeReply struct {
	id     int
	items  []currentGrant
	notice string
}

func (m screen) openGrantRevoke() (screen, tea.Cmd) {
	m.mode, m.choices = grantRevokeMode, nil
	m.revokeGrant = grantRevokeState{phase: "loading"}
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodGet, "sync/grants", nil)
		var rows []currentGrant
		fail := grantRevokeReply{id: id, notice: "Receiving grants unavailable."}
		if err != nil || json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 128 {
			return fail
		}
		seen := map[string]bool{}
		out := []currentGrant{}
		for _, v := range rows {
			if seen[v.Name] {
				return fail
			}
			seen[v.Name] = true
			_, pinErr := hex.DecodeString(v.Pin)
			_, revErr := hex.DecodeString(v.Revision)
			if syncDraftGrant.MatchString(v.Name) && len(v.Pin) == 64 && pinErr == nil && len(v.Revision) == 64 && revErr == nil &&
				v.Peer != "" && len(v.Peer) <= 100 && filepath.IsAbs(v.Root) && len(v.Root) <= 4096 {
				out = append(out, v)
			}
		}
		if len(out) == 0 {
			return grantRevokeReply{id: id, notice: "No receiving grants with a current revision."}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return grantRevokeReply{id: id, items: out}
	}
}

func (m screen) onGrantRevoke(r grantRevokeReply) screen {
	if m.mode != grantRevokeMode || m.request != r.id {
		return m
	}
	if m.revokeGrant.phase == "loading" && len(r.items) > 0 {
		m.revokeGrant = grantRevokeState{items: r.items, phase: "choose"}
	} else {
		m.revokeGrant = grantRevokeState{phase: "result", notice: r.notice}
	}
	return m
}

func (m screen) confirmGrantRevoke() (screen, tea.Cmd) {
	_, ok := m.grantRevokeReview()
	if !ok {
		return m, nil
	}
	item := m.revokeGrant.items[m.revokeGrant.index]
	m.request++
	m.revokeGrant.phase = "working"
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		route := "sync/grants/" + url.PathEscape(item.Name) + "?" + url.Values{"expected_revision": {item.Revision}}.Encode()
		raw, err := client.Call(c, state, http.MethodDelete, route, nil)
		var receipt struct {
			OK bool `json:"ok"`
		}
		if err != nil || json.Unmarshal(raw, &receipt) != nil || !receipt.OK {
			return grantRevokeReply{id: id, notice: "Could not confirm removal. Refresh first."}
		}
		return grantRevokeReply{id: id, notice: "Reviewed grant revoked. Files were not deleted."}
	}
}

func (m screen) grantRevokeKey(key tea.KeyMsg) (screen, tea.Cmd) {
	if key.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if key.String() == "esc" {
		m.revokeGrant = grantRevokeState{}
		return m.loadSyncReview()
	}
	d := &m.revokeGrant
	switch d.phase {
	case "choose":
		switch key.String() {
		case "j", "down":
			if d.index+1 < len(d.items) {
				d.index++
			}
		case "k", "up":
			if d.index > 0 {
				d.index--
			}
		case "enter":
			if len(d.items) > 0 {
				d.phase = "review"
			}
		}
	case "review":
		switch key.String() {
		case "n":
			d.phase = "choose"
		case "y":
			return m.confirmGrantRevoke()
		}
	}
	return m, nil
}

func (m screen) grantRevokeReview() ([]string, bool) {
	d := m.revokeGrant
	if d.phase != "review" || d.index < 0 || d.index >= len(d.items) {
		return nil, false
	}
	item := d.items[d.index]
	width, height := m.receiverGrantWidth(), m.height
	if height <= 0 {
		height = 24
	}
	if width < 32 {
		return nil, false
	}
	var lines []string
	for _, v := range []string{
		"Grant: " + item.Name,
		"Sender: " + strconv.QuoteToASCII(item.Peer),
		"Fingerprint: " + item.Pin,
		"Folder: " + strconv.QuoteToASCII(item.Root),
		"Remove this sender's receiving grant?",
		"Existing files are not deleted.",
	} {
		for len(v) > width {
			lines = append(lines, v[:width])
			v = v[width:]
		}
		lines = append(lines, v)
	}
	return lines, len(lines)+3 <= height
}

func (m screen) grantRevokeView() string {
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(grantRevokeMode)
	d := m.revokeGrant
	if d.notice != "" {
		line(d.notice)
	}
	switch d.phase {
	case "loading":
		line("Reading receiving grants...")
	case "choose":
		line("Grant: " + d.items[d.index].Name)
		line("j/k Choose  Enter Review")
	case "review":
		if lines, ok := m.grantRevokeReview(); ok {
			for _, r := range lines {
				line(r)
			}
			line("y Revoke  n Back")
		} else {
			line("Enlarge terminal to review.")
			line("n Back")
		}
	case "working":
		line("Removing only the reviewed revision...")
	}
	line("esc Back")
	return b.String()
}
