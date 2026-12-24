package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

type homePerson struct {
	Name, Fingerprint, Presence string
	Mine                        bool
}
type homeNearby struct{ Name, Address string }
type homeIncoming struct {
	ID, Peer, Name, Kind string
	Size                 int64
}
type homeSending struct {
	Peer, State string
	Bytes, Sent int64
}
type homePairing struct {
	ID, Name, Code, State string
	Incoming              bool
}
type terminalHome struct {
	Revision  string                                `json:"revision"`
	Listening struct{ Asked, On bool }              `json:"listening"`
	People    []homePerson                          `json:"people"`
	Nearby    []homeNearby                          `json:"nearby"`
	Pairing   *homePairing                          `json:"pairing"`
	Incoming  []homeIncoming                        `json:"incoming"`
	Sending   []homeSending                         `json:"sending"`
	Received  []struct{ Name, Sender, Kind string } `json:"received"`
}
type homeResult struct {
	view terminalHome
	err  error
}
type homeModel struct {
	ctx           context.Context
	state         string
	view          terminalHome
	selected      int
	pending       []string
	notice        string
	choose        *homePerson
	width, height int
}

func (m homeModel) poll() tea.Cmd {
	rev := m.view.Revision
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 12*time.Second)
		defer cancel()
		raw, err := client.Call(ctx, m.state, "GET", "home?since="+rev, nil)
		var v terminalHome
		if err == nil {
			err = json.Unmarshal(raw, &v)
		}
		return homeResult{v, err}
	}
}
func (m homeModel) Init() tea.Cmd { return m.poll() }
func (m homeModel) rows() []string {
	rows := []string{"My devices"}
	for _, p := range m.view.People {
		if !p.Mine {
			continue
		}
		s := "  " + cleanTerminal(p.Name)
		if p.Presence == "away" {
			s += "  Away"
		}
		for _, j := range m.view.Sending {
			if j.Peer == p.Name && (j.State == "sending" || j.State == "asking" || j.State == "waiting") {
				if j.State == "sending" {
					percent := 0
					if j.Bytes > 0 {
						percent = int(j.Sent * 100 / j.Bytes)
					}
					filled := min(percent/10, 9)
					s += fmt.Sprintf("  [%s%s]", strings.Repeat("=", filled), strings.Repeat(" ", 10-filled))
				} else if j.State == "asking" {
					s += "  Waiting for a yes"
				} else {
					s += "  Starting"
				}
			}
		}
		rows = append(rows, s)
	}
	rows = append(rows, "People")
	for _, p := range m.view.People {
		if !p.Mine {
			s := "  " + cleanTerminal(p.Name)
			for _, j := range m.view.Sending {
				if j.Peer == p.Name && (j.State == "sending" || j.State == "asking" || j.State == "waiting") {
					if j.State == "sending" {
						percent := 0
						if j.Bytes > 0 {
							percent = int(j.Sent * 100 / j.Bytes)
						}
						filled := min(percent/10, 9)
						s += fmt.Sprintf("  [%s%s]", strings.Repeat("=", filled), strings.Repeat(" ", 10-filled))
					} else if j.State == "asking" {
						s += "  Waiting for a yes"
					} else {
						s += "  Starting"
					}
				}
			}
			rows = append(rows, s)
		}
	}
	rows = append(rows, "Nearby")
	for _, p := range m.view.Nearby {
		rows = append(rows, "  "+cleanTerminal(p.Name))
	}
	rows = append(rows, "Received")
	for _, r := range m.view.Received {
		rows = append(rows, "  "+cleanTerminal(r.Name)+" · "+cleanTerminal(r.Sender))
	}
	return rows
}
func (m homeModel) View() string {
	rows := m.rows()
	width := m.width
	if width <= 0 {
		width = 80
	}
	var b strings.Builder
	fmt.Fprintln(&b, "MeDrop")
	if !m.view.Listening.Asked {
		fmt.Fprintln(&b, "Receive files here?  y Yes  n Not now")
	} else {
		state := "off"
		if m.view.Listening.On {
			state = "on"
		}
		fmt.Fprintf(&b, "Receiving %s  (r toggle)\n", state)
	}
	for i, row := range rows {
		prefix := "  "
		if i == m.selected {
			prefix = "> "
		}
		if len(prefix+row) > width {
			row = row[:max(0, width-len(prefix))]
		}
		fmt.Fprintln(&b, prefix+row)
	}
	if m.view.Pairing != nil {
		p := m.view.Pairing
		fmt.Fprintln(&b, cleanTerminal(p.Name))
		if p.Code != "" {
			fmt.Fprintf(&b, "\n  %s %s\n", p.Code[:min(3, len(p.Code))], p.Code[min(3, len(p.Code)):])
		}
		if p.State == "compare" {
			fmt.Fprintln(&b, "Same code on both?  m mine  s someone else's  n no")
		}
	}
	if len(m.view.Incoming) > 0 {
		a := m.view.Incoming[0]
		fmt.Fprintf(&b, "Incoming from %s  a accept  d decline\n", cleanTerminal(a.Peer))
	}
	if m.notice != "" {
		fmt.Fprintln(&b, cleanTerminal(m.notice))
	}
	if m.choose != nil {
		fmt.Fprintf(&b, "Send to %s\n  Files  Text (f / t)\n", cleanTerminal(m.choose.Name))
	}
	fmt.Fprintln(&b, "↑/↓ or j/k move  enter choose  A Advanced  x quit")
	return strings.TrimSuffix(b.String(), "\n")
}
func cleanTerminal(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return -1
		}
		return r
	}, s)
}
func (m homeModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch x := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = x.Width, x.Height
	case homeResult:
		if x.err == nil && x.view.Revision != "" {
			m.view = x.view
		}
		if x.err != nil {
			m.notice = "Could not refresh devices"
		}
		return m, m.poll()
	case tea.KeyMsg:
		if x.Paste || x.Alt {
			return m, nil
		}
		switch x.String() {
		case "ctrl+c", "x":
			return m, tea.Quit
		case "A":
			return screen{ctx: m.ctx, state: m.state, title: "Overview", body: "Choose a view.", color: os.Getenv("NO_COLOR") == ""}, nil
		case "j", "down":
			m.choose = nil
			m.selected = min(m.selected+1, len(m.rows())-1)
		case "k", "up":
			m.choose = nil
			m.selected = max(0, m.selected-1)
		case "f":
			if m.choose != nil {
				return m.openFilePicker(*m.choose)
			}
		case "t", "M":
			if m.choose != nil {
				return m.openText(*m.choose)
			}
		case "r":
			if m.view.Listening.Asked {
				return m, homePost(m, "listening", map[string]bool{"on": !m.view.Listening.On})
			}
		case "y":
			if !m.view.Listening.Asked {
				return m, homePost(m, "listening", map[string]bool{"on": true})
			}
		case "a", "d":
			if len(m.view.Incoming) > 0 {
				action := "decline"
				if x.String() == "a" {
					action = "approve"
				}
				return m, homePost(m, "incoming/decision", map[string]string{"id": m.view.Incoming[0].ID, "action": action})
			}
		case "n":
			if m.view.Pairing != nil && m.view.Pairing.State == "compare" {
				return m, homePost(m, "pair/cancel", map[string]string{"id": m.view.Pairing.ID})
			}
			if !m.view.Listening.Asked {
				return m, homePost(m, "listening", map[string]bool{"on": false})
			}
		case "m", "s":
			if m.view.Pairing != nil && m.view.Pairing.State == "compare" {
				mode := "manual"
				if x.String() == "m" {
					mode = "automatic"
				}
				return m, homePost(m, "pair/confirm", map[string]string{"id": m.view.Pairing.ID, "mode": mode})
			}
		case "enter":
			if m.selected < len(m.rows()) {
				row := strings.TrimPrefix(m.rows()[m.selected], "  ")
				if row != m.rows()[m.selected] {
					for _, p := range m.view.Nearby {
						if cleanTerminal(p.Name) == row {
							return m, homePost(m, "pair/nearby/start", map[string]string{"name": p.Name, "address": p.Address})
						}
					}
					for _, p := range m.view.People {
						if cleanTerminal(p.Name) == row || strings.HasPrefix(row, cleanTerminal(p.Name)+"  [") || strings.HasPrefix(row, cleanTerminal(p.Name)+"  Starting") || strings.HasPrefix(row, cleanTerminal(p.Name)+"  Waiting for a yes") {
							m.choose = &p
							break
						}
					}
				}
			}
		}
	}
	return m, nil
}
func (m homeModel) openFilePicker(p homePerson) (tea.Model, tea.Cmd) {
	s := screen{ctx: m.ctx, state: m.state, title: "Selected device", mode: "device", target: choice{Label: p.Name, Value: p.Name, Pin: p.Fingerprint}, color: os.Getenv("NO_COLOR") == ""}
	dir, err := os.Getwd()
	if err != nil {
		m.notice = "Could not open files"
		return m, nil
	}
	s.dir = dir
	s, cmd := s.selectFrom("files")
	return s, cmd
}
func (m homeModel) openText(p homePerson) (tea.Model, tea.Cmd) {
	s := screen{ctx: m.ctx, state: m.state, target: choice{Label: p.Name, Value: p.Name, Pin: p.Fingerprint}, color: os.Getenv("NO_COLOR") == ""}
	return s.openCompose()
}
func homePost(m homeModel, route string, payload any) tea.Cmd {
	return func() tea.Msg {
		_, err := client.Call(m.ctx, m.state, "POST", route, payload)
		if err != nil {
			return homeResult{err: err}
		}
		return homeResult{}
	}
}
