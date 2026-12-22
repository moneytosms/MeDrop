package tui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"
	"deviceshare/internal/clipboard"
	tea "github.com/charmbracelet/bubbletea"
)

const clipboardPullMode = "Receive clipboard offer"

type clipboardPullState struct {
	peers                          []syncDraftPeer
	index                          int
	phase, format, excerpt, notice string
	size                           int
	revealed                       bool
}

type clipboardPullReply struct {
	id                      int
	peers                   []syncDraftPeer
	format, excerpt, notice string
	size                    int
}

func (m screen) openClipboardPull() (screen, tea.Cmd) {
	m.mode, m.choices = clipboardPullMode, nil
	m.clipboardPull = clipboardPullState{phase: "loading"}
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodGet, "peers", nil)
		var rows []syncDraftPeer
		if err != nil || json.Unmarshal(raw, &rows) != nil {
			return clipboardPullReply{id: id, notice: "Paired devices unavailable."}
		}
		out := make([]syncDraftPeer, 0, len(rows))
		seen := map[string]bool{}
		for _, v := range rows {
			if seen[v.Name] {
				return clipboardPullReply{id: id, notice: "Paired devices unavailable."}
			}
			seen[v.Name] = true
			if _, err := hex.DecodeString(v.Pin); err == nil && len(v.Pin) == 64 && len(v.Name) > 0 && len(v.Name) <= 100 {
				out = append(out, v)
			}
		}
		if len(out) == 0 {
			return clipboardPullReply{id: id, notice: "No eligible paired peers."}
		}
		return clipboardPullReply{id: id, peers: out}
	}
}

func (m screen) onClipboardPull(r clipboardPullReply) screen {
	if m.mode != clipboardPullMode || m.request != r.id {
		return m
	}
	v := &m.clipboardPull
	if v.phase == "loading" && len(r.peers) > 0 {
		v.peers = r.peers
		v.phase = "choose"
		return m
	}
	v.phase, v.notice, v.format, v.excerpt, v.size = "result", r.notice, r.format, r.excerpt, r.size
	return m
}

func (m screen) canReviewClipboardPull() bool {
	return (m.width <= 0 || m.width >= 42) && (m.height <= 0 || m.height >= 10)
}

func (m screen) pullSelectedClipboard() (screen, tea.Cmd) {
	v := m.clipboardPull
	p := v.peers[v.index]
	m.request++
	m.clipboardPull.phase = "working"
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodPost, "clipboard/pull", map[string]string{"peer": p.Name, "target_fingerprint": p.Pin})
		fail := clipboardPullReply{id: id, notice: "Could not confirm a text offer from this peer."}
		var v struct {
			clipboard.Metadata
			Text   string          `json:"text"`
			PNG    json.RawMessage `json:"png"`
			File   json.RawMessage `json:"file_ref"`
			Ticket json.RawMessage `json:"file_request"`
		}
		if err != nil || len(raw) > clipboard.MaxTextBytes*6+1024 || !utf8.Valid(raw) ||
			json.Unmarshal(raw, &v) != nil || len(v.PNG) != 0 || len(v.File) != 0 || len(v.Ticket) != 0 ||
			!v.Metadata.Verify(v.Text) {
			return fail
		}
		typ := v.Format
		if typ == "" {
			typ = "text"
		}
		return clipboardPullReply{id: id, format: typ, size: len(v.Text), excerpt: clipboardTerminalExcerpt(v.Text)}
	}
}

func clipboardTerminalExcerpt(text string) string {
	var b strings.Builder
	n := 0
	for _, r := range text {
		if n == 160 {
			b.WriteString("…")
			break
		}
		b.WriteRune(r)
		n++
	}
	return strconv.QuoteToASCII(b.String())
}

func (m screen) clipboardPullKey(key tea.KeyMsg) (screen, tea.Cmd) {
	if key.Paste || key.Alt {
		return m, nil
	}
	if key.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if key.String() == "esc" {
		m.request++
		m.clipboardPull = clipboardPullState{}
		m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
		return m, nil
	}
	d := &m.clipboardPull
	switch d.phase {
	case "choose":
		switch key.String() {
		case "j", "down":
			if d.index+1 < len(d.peers) {
				d.index++
			}
		case "k", "up":
			if d.index > 0 {
				d.index--
			}
		case "enter":
			if len(d.peers) > 0 {
				d.phase = "review"
			}
		}
	case "review":
		switch key.String() {
		case "n":
			d.phase = "choose"
		case "y":
			if m.canReviewClipboardPull() && len(d.peers) > d.index {
				label := "From: " + strconv.QuoteToASCII(d.peers[d.index].Name)
				if m.fit(label) == label {
					return m.pullSelectedClipboard()
				}
			}
		}
	case "result":
		if key.String() == "p" && d.excerpt != "" {
			d.revealed = !d.revealed
		}
	}
	return m, nil
}

func (m screen) clipboardPullView() string {
	v := m.clipboardPull
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(clipboardPullMode)
	if v.notice != "" {
		line(v.notice)
	}
	switch v.phase {
	case "loading":
		line("Reading saved peers...")
	case "choose":
		line("From: " + strconv.QuoteToASCII(v.peers[v.index].Name))
		line("j/k Choose   Enter Review")
	case "review":
		if !m.canReviewClipboardPull() {
			line("Enlarge terminal to review.")
			break
		}
		p := v.peers[v.index]
		label := "From: " + strconv.QuoteToASCII(p.Name)
		if m.fit(label) != label {
			line("Enlarge terminal to read the peer name.")
			break
		}
		line(label)
		line("Fingerprint: " + p.Pin[:24])
		line(p.Pin[24:48])
		line(p.Pin[48:])
		line("Pulling consumes the current one-time offer.")
		line("May save it if local history is on.")
		line("No system clipboard write.")
		line("y Pull   n Back")
	case "working":
		line("Waiting for the selected peer...")
	case "result":
		if v.format != "" {
			line(fmt.Sprintf("Received %s (%d bytes).", v.format, v.size))
			if v.revealed {
				width := m.receiverGrantWidth()
				text := v.excerpt
				for len(text) > width {
					line(text[:width])
					text = text[width:]
				}
				line(text)
				line("p Hide preview")
			} else {
				line("p Reveal short, escaped preview")
			}
		}
	}
	line("esc Close and forget preview")
	return b.String()
}
