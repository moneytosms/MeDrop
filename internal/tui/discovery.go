package tui

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/discovery"
	tea "github.com/charmbracelet/bubbletea"
)

const discoveryMode = "Browse LAN hints"

type discoveryDraft struct {
	phase, query, notice string
	rows                 []discovery.Candidate
	selected             discovery.Candidate
	index                int
	search               bool
}
type discoveryReply struct {
	id          int
	rows        []discovery.Candidate
	unavailable bool
}

func (m screen) openDiscovery() (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = discoveryMode, discoveryMode, nil
	m.target = choice{}
	m.lan = discoveryDraft{phase: "loading"}
	id, ctx, browse := m.request, m.ctx, m.discoveryBrowse
	if browse == nil {
		browse = discovery.Browse
	}
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		rows, e := browse(c)
		return discoveryReply{id: id, rows: rows, unavailable: e != nil}
	}
}
func validDiscoveryHint(row discovery.Candidate) bool {
	if row.Name == "" || len(row.Name) > 48 || !utf8.ValidString(row.Name) || strings.TrimSpace(row.Name) != row.Name {
		return false
	}
	for _, r := range row.Name {
		if !(unicode.IsLetter(r) || unicode.IsNumber(r) || r == ' ' || r == '-' || r == '_') {
			return false
		}
	}
	host, port, e := net.SplitHostPort(row.Address)
	n, err := strconv.Atoi(port)
	ip, ie := netip.ParseAddr(host)
	return e == nil && err == nil && ie == nil && ip.Zone() == "" && ip.Unmap().IsPrivate() && n >= 1 && n <= 65535 && strconv.Itoa(n) == port
}
func (m screen) onDiscovery(r discoveryReply) screen {
	if m.mode != discoveryMode || m.request != r.id || m.lan.phase != "loading" {
		return m
	}
	d := &m.lan
	d.phase = "list"
	if r.unavailable {
		d.notice = "LAN discovery unavailable."
		return m
	}
	seen := map[string]bool{}
	for _, row := range r.rows {
		if len(d.rows) >= 128 {
			break
		}
		if validDiscoveryHint(row) && !seen[row.Address] {
			d.rows = append(d.rows, row)
			seen[row.Address] = true
		}
	}
	if len(d.rows) == 0 {
		d.notice = "No LAN hints found. Manual address pairing is still available."
	}
	return m
}
func (d discoveryDraft) visible() []discovery.Candidate {
	if d.query == "" {
		return d.rows
	}
	needle := strings.ToLower(d.query)
	var out []discovery.Candidate
	for _, r := range d.rows {
		if strings.Contains(strings.ToLower(r.Name+" "+r.Address), needle) {
			out = append(out, r)
		}
	}
	return out
}
func (m screen) discoveryReviewRows() ([]string, bool) {
	if m.width < 40 || m.height < 10 || !validDiscoveryHint(m.lan.selected) {
		return nil, false
	}
	values := []string{"Unverified LAN hint, NOT a trusted identity.", "Advertised name: " + strconv.QuoteToASCII(m.lan.selected.Name), "Advertised address: " + strconv.QuoteToASCII(m.lan.selected.Address), "No fingerprint was discovered.", "Enter a separately verified full fingerprint to pair.", "P Open manual fingerprint entry (no connection or trust)."}
	rows := []string{}
	for _, s := range values {
		for len(s) > m.width-2 {
			rows = append(rows, s[:m.width-2])
			s = s[m.width-2:]
		}
		rows = append(rows, s)
	}
	return rows, len(rows)+4 <= m.height
}
func (m screen) discoveryKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.lan
	if k.Alt {
		return m, nil
	}
	if k.Paste && !d.search {
		return m, nil
	}
	if !k.Paste {
		switch k.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc":
			if d.search {
				d.search, d.query, d.index = false, "", 0
				return m, nil
			}
			if d.phase == "review" {
				d.phase = "list"
				return m, nil
			}
			m.request++
			m.lan = discoveryDraft{}
			m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
			return m, nil
		}
	}
	if d.phase == "review" {
		if k.String() == "P" {
			if _, ok := m.discoveryReviewRows(); ok {
				selected := d.selected
				m.lan = discoveryDraft{}
				m, cmd := m.beginTrust(trustPin)
				m.trust.values[0], m.trust.values[1] = selected.Name, selected.Address
				return m, cmd
			}
		}
		return m, nil
	}
	if d.phase != "list" {
		return m, nil
	}
	if d.search {
		switch k.Type {
		case tea.KeyEnter:
			if !k.Paste {
				d.search = false
			}
		case tea.KeyBackspace:
			if len(d.query) > 0 {
				_, n := utf8.DecodeLastRuneInString(d.query)
				d.query = d.query[:len(d.query)-n]
				d.index = 0
			}
		case tea.KeyRunes, tea.KeySpace:
			s := string(k.Runes)
			if k.Type == tea.KeySpace {
				s = " "
			}
			if len(d.query)+len(s) <= 96 && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl) {
				d.query += s
				d.index = 0
			}
		}
		return m, nil
	}
	rows := d.visible()
	switch k.String() {
	case "/":
		d.search = true
		return m, nil
	case "r":
		return m.openDiscovery()
	case "j", "down":
		if d.index+1 < len(rows) {
			d.index++
		}
	case "k", "up":
		if d.index > 0 {
			d.index--
		}
	case "enter":
		if d.index >= 0 && d.index < len(rows) {
			d.selected = rows[d.index]
			d.phase = "review"
		}
	}
	return m, nil
}
func (m screen) discoveryView() string {
	d := m.lan
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(discoveryMode)
	line("Unverified only. Never auto-trusted or dialed.")
	if d.notice != "" {
		line(d.notice)
	}
	switch d.phase {
	case "loading":
		line("Browsing local multicast once...")
	case "list":
		if d.search || d.query != "" {
			line("Search: " + strconv.QuoteToASCII(d.query))
		}
		rows := d.visible()
		if len(rows) == 0 && d.notice == "" {
			line("No matching hints.")
		}
		height := max(1, min(14, m.height-7))
		base := d.index / height * height
		for i := base; i < len(rows) && i < base+height; i++ {
			mark := "  "
			if i == d.index {
				mark = "> "
			}
			line(mark + strconv.QuoteToASCII(rows[i].Name) + " " + strconv.QuoteToASCII(rows[i].Address))
		}
		if d.search {
			line("Enter Apply  Esc Clear")
		} else {
			line("j/k Navigate  Enter Review  / Search  r Browse again")
		}
	case "review":
		rows, ok := m.discoveryReviewRows()
		if !ok {
			line("Enlarge terminal to review full hint.")
		} else {
			for _, r := range rows {
				line(r)
			}
		}
	}
	line("Esc Back")
	return b.String()
}
