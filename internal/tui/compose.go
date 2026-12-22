package tui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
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

const composeMode = "Compose a message"

type composeState struct {
	phase, format, text, notice string
	peers                       []syncDraftPeer
	index                       int
	prepared                    *client.PreparedClipboardPNG
}
type composeReply struct {
	id            int
	phase, notice string
	peers         []syncDraftPeer
	prepared      *client.PreparedClipboardPNG
}

func composeValidPeer(p syncDraftPeer) bool {
	_, err := hex.DecodeString(p.Pin)
	return p.Name != "" && len(p.Name) <= 100 && len(p.Pin) == 64 && strings.ToLower(p.Pin) == p.Pin && err == nil
}
func (m screen) openCompose() (screen, tea.Cmd) {
	target := m.target
	m.mode, m.title, m.choices = composeMode, composeMode, nil
	m.compose = composeState{phase: "loading"}
	m.request++
	if target.Value != "" {
		p := syncDraftPeer{Name: target.Value, Pin: target.Pin}
		if !composeValidPeer(p) {
			m.compose.phase, m.compose.notice = "result", "Paired device identity unavailable."
			return m, nil
		}
		m.compose.peers, m.compose.phase = []syncDraftPeer{p}, "format"
		return m, nil
	}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodGet, "peers", nil)
		fail := composeReply{id: id, phase: "loading", notice: "Paired devices unavailable."}
		var rows []syncDraftPeer
		if err != nil || !utf8.Valid(raw) || json.Unmarshal(raw, &rows) != nil {
			return fail
		}
		seen := map[string]bool{}
		for _, p := range rows {
			if !composeValidPeer(p) || seen[p.Name] {
				return fail
			}
			seen[p.Name] = true
		}
		if len(rows) == 0 {
			fail.notice = "No paired devices."
			return fail
		}
		return composeReply{id: id, phase: "loading", peers: rows}
	}
}
func (m screen) onCompose(r composeReply) screen {
	if m.mode != composeMode || m.request != r.id || m.compose.phase != r.phase {
		r.prepared.Release()
		return m
	}
	if r.phase == "preparing" {
		if r.prepared != nil {
			m.compose.phase, m.compose.prepared = "review", r.prepared
		} else {
			m.compose.phase, m.compose.notice = "edit", r.notice
		}
		return m
	}
	if r.phase == "loading" && len(r.peers) > 0 {
		m.compose.peers, m.compose.phase = r.peers, "choose"
		return m
	}
	m.compose.phase, m.compose.notice, m.compose.text = "result", r.notice, ""
	return m
}
func parseComposeFileRef(text string) (client.ClipboardFileRef, error) {
	name, raw, ok := strings.Cut(text, "\n")
	n, err := strconv.ParseInt(raw, 10, 64)
	if !ok || err != nil || n < 0 || strconv.FormatInt(n, 10) != raw {
		return client.ClipboardFileRef{}, errors.New("Enter a basename, newline, then nonnegative decimal byte size.")
	}
	ref := client.ClipboardFileRef{Name: name, SizeBytes: n}
	_, err = client.DescribeClipboardFileRef(ref)
	return ref, err
}
func composeMeta(d composeState) (clipboard.Metadata, error) {
	if d.format == "png" {
		p, ok := d.prepared.Metadata()
		if !ok {
			return clipboard.Metadata{}, errors.New("Prepare a valid PNG first.")
		}
		return clipboard.Metadata{Format: p.Format, Size: p.Size, Digest: p.Digest}, nil
	}
	if d.format == "file-ref" {
		ref, err := parseComposeFileRef(d.text)
		if err != nil {
			return clipboard.Metadata{}, err
		}
		return client.DescribeClipboardFileRef(ref)
	}
	format := d.format
	if format == "message" {
		format = "text"
	}
	return clipboard.Describe(format, d.text)
}
func (m screen) composeReviewRows() ([]string, bool) {
	d := m.compose
	if d.index < 0 || d.index >= len(d.peers) || m.width < 42 || m.height < 10 {
		return nil, false
	}
	p := d.peers[d.index]
	meta, err := composeMeta(d)
	if err != nil || !composeValidPeer(p) {
		return nil, false
	}
	action := "One-time clipboard offer: " + d.format
	if d.format == "message" {
		action = "Queue text message"
	}
	values := []string{action, "To: " + strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Pin, fmt.Sprintf("Payload bytes: %d", meta.Size), "SHA-256: " + meta.Digest}
	if d.format == "file-ref" {
		ref, err := parseComposeFileRef(d.text)
		if err != nil {
			return nil, false
		}
		values = append(values, "Basename: "+strconv.QuoteToASCII(ref.Name), fmt.Sprintf("Advertised file bytes: %d", ref.SizeBytes), "Metadata only; no file is read or sent.")
	}
	if d.format == "png" {
		p, ok := d.prepared.Metadata()
		if !ok {
			return nil, false
		}
		values = append(values, "Source: "+strconv.QuoteToASCII(d.text), fmt.Sprintf("PNG: %d x %d pixels", p.Width, p.Height), "Reviewed frozen PNG bytes; no OS clipboard read.")
	}
	if d.format != "message" {
		values = append(values, "Replaces any earlier local clipboard offer.")
	}
	rows := []string{}
	for _, row := range values {
		for len(row) > m.width-2 {
			rows = append(rows, row[:m.width-2])
			row = row[m.width-2:]
		}
		rows = append(rows, row)
	}
	for _, row := range rows {
		if m.fit(row) != row {
			return nil, false
		}
	}
	return rows, len(rows)+4 <= m.height
}
func (m screen) composeSubmit() (screen, tea.Cmd) {
	d := m.compose
	meta, err := composeMeta(d)
	if err != nil {
		return m, nil
	}
	p := d.peers[d.index]
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.compose.phase, m.compose.text, m.compose.prepared = "working", "", nil
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		fail := composeReply{id: id, phase: "working", notice: "Submission not confirmed. Inspect the recipient or queue before trying again."}
		payload := map[string]string{"peer": p.Name, "target_fingerprint": p.Pin, "text": d.text}
		if d.format == "message" {
			payload["kind"] = "text"
			raw, e := client.Call(c, state, http.MethodPost, "send", payload)
			var r struct {
				ID, Peer, Kind, Status string
				Pin                    string `json:"target_fingerprint"`
			}
			if e != nil || json.Unmarshal(raw, &r) != nil || r.ID == "" || r.Peer != p.Name || r.Pin != p.Pin || r.Kind != "text" || r.Status != "queued" {
				return fail
			}
			return composeReply{id: id, phase: "working", notice: "Text message queued (delivery not confirmed)."}
		}

		if d.format == "png" {
			defer d.prepared.Release()
			if _, e := client.OfferPinnedPreparedClipboardPNG(c, state, p.Name, p.Pin, d.prepared); e != nil {
				return fail
			}
			return composeReply{id: id, phase: "working", notice: "Frozen PNG offer created; recipient can accept it once."}
		}
		if d.format == "file-ref" {
			ref, e := parseComposeFileRef(d.text)
			if e != nil {
				return fail
			}
			raw, e := client.Call(c, state, http.MethodPost, "clipboard/offer-file-ref", map[string]any{"peer": p.Name, "target_fingerprint": p.Pin, "file_ref": ref})
			var r client.ClipboardFileRefOffer
			if e != nil || json.Unmarshal(raw, &r) != nil || r.Metadata != meta || r.OfferID == "" || r.Expires.IsZero() {
				return fail
			}
			return composeReply{id: id, phase: "working", notice: "File reference offer created; no file sent."}
		}
		payload["format"] = d.format
		raw, e := client.Call(c, state, http.MethodPost, "clipboard/offer", payload)
		var r client.TypedClipboardOffer
		if e != nil || json.Unmarshal(raw, &r) != nil || r.Metadata != meta || r.OfferID == "" || r.Expires.IsZero() {
			return fail
		}
		return composeReply{id: id, phase: "working", notice: "Clipboard offer created; recipient can accept it once."}
	}
}
func (m screen) composeKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.compose
	if k.Alt {
		return m, nil
	}
	if !k.Paste {
		switch k.String() {
		case "ctrl+c":
			d.prepared.Release()
			m.compose = composeState{}
			return m, tea.Quit
		case "esc":
			if d.phase == "working" {
				return m, nil
			}
			m.request++
			d.prepared.Release()
			m.compose = composeState{}
			m.target = choice{}
			m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
			return m, nil
		}
	}
	if k.Paste && d.phase != "edit" {
		return m, nil
	}
	switch d.phase {
	case "choose":
		switch k.String() {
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
				d.phase = "format"
			}
		}
	case "format":
		switch k.String() {
		case "1":
			d.format = "message"
		case "2":
			d.format = "text"
		case "3":
			d.format = "html"
		case "4":
			d.format = "url"
		case "5":
			d.format = "file-ref"
		case "6":
			d.format = "png"
		default:
			return m, nil
		}
		d.phase = "edit"
	case "edit":
		d.notice = ""
		if !k.Paste {
			switch k.String() {
			case "ctrl+r":
				if d.format == "png" {
					if len(d.text) == 0 || len(d.text) > 4096 || strings.ContainsAny(d.text, "\r\n") {
						d.notice = "Enter one local PNG path."
						return m, nil
					}
					path := d.text
					m.request++
					id := m.request
					d.phase = "preparing"
					return m, func() tea.Msg {
						p, e := client.PrepareClipboardPNG(path)
						if e != nil {
							return composeReply{id: id, phase: "preparing", notice: "Could not prepare a regular PNG (up to 8 MiB)."}
						}
						return composeReply{id: id, phase: "preparing", prepared: p}
					}
				}
				if _, e := composeMeta(*d); e != nil {
					d.notice = e.Error()
				} else {
					d.phase = "review"
				}
				return m, nil
			case "ctrl+u":
				d.text = ""
				return m, nil
			case "backspace":
				if len(d.text) > 0 {
					_, n := utf8.DecodeLastRuneInString(d.text)
					d.text = d.text[:len(d.text)-n]
				}
				return m, nil
			}
		}
		s := ""
		if k.Type == tea.KeyRunes {
			s = string(k.Runes)
		} else if !k.Paste && k.Type == tea.KeyEnter {
			s = "\n"
		} else if !k.Paste && k.Type == tea.KeySpace {
			s = " "
		} else if !k.Paste && k.Type == tea.KeyTab {
			s = "\t"
		}
		if !utf8.ValidString(s) || strings.ContainsRune(s, 0) || len(d.text)+len(s) > clipboard.MaxTextBytes {
			d.text = ""
			d.notice = "Input cleared: exceeds 64 KiB or contains invalid text."
			return m, nil
		}
		d.text += s
	case "review":
		if k.String() == "n" || k.String() == "enter" {
			d.prepared.Release()
			d.prepared = nil
			d.phase = "edit"
			return m, nil
		}
		if k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] == 'y' {
			if _, ok := m.composeReviewRows(); ok {
				return m.composeSubmit()
			}
		}
	}
	return m, nil
}
func (m screen) composeView() string {
	d := m.compose
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(composeMode)
	if d.notice != "" {
		line(d.notice)
	}
	switch d.phase {
	case "loading":
		line("Reading paired devices...")
	case "choose":
		line("To: " + strconv.QuoteToASCII(d.peers[d.index].Name))
		line("j/k Choose   Enter Select")
	case "format":
		line("1 Text message (queued)")
		line("2 Clipboard text offer")
		line("3 Clipboard HTML source offer")
		line("4 Clipboard URL offer")
		line("5 Clipboard file reference (metadata only)")
		line("6 Clipboard PNG from local file")
	case "edit":
		if d.format == "png" {
			line("Enter the path of a local regular PNG file.")
			line("Ctrl+R reads a bounded copy for review.")
		} else if d.format == "file-ref" {
			line("Basename, then Enter, then advertised size in bytes.")
			line("Metadata only; do not enter a file path.")
		} else {
			line(d.format + ": type or paste literal content")
		}
		r := []rune(d.text)
		if len(r) > 80 {
			r = r[len(r)-80:]
		}
		line("Tail: " + strconv.QuoteToASCII(string(r)))
		line(fmt.Sprintf("%d UTF-8 bytes", len(d.text)))
		line("Enter Newline  Ctrl+U Clear")
		line("Ctrl+R Review")
	case "review":
		rows, ok := m.composeReviewRows()
		if !ok {
			line("Enlarge the terminal to review the full identity.")
		} else {
			for _, r := range rows {
				line(r)
			}
			line("y Submit   n/Edit (default No)")
		}
	case "preparing":
		line("Reading and validating selected local PNG…")
	case "working":
		line("Submitting once…")
		line("Please wait.")
	}
	if d.phase != "working" {
		line("Esc Back")
	}
	return b.String()
}
