package tui

import (
	"context"
	"deviceshare/internal/clipboard"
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
	tea "github.com/charmbracelet/bubbletea"
)

const clipboardPendingMode = "Check a pending clipboard offer"
const clipboardPendingUnknown = "No pending offer could be confirmed."

type clipboardPendingState struct {
	phase, message string
	preview        string
	rich           clipboard.RichPendingMeta
	destination    string
	offset         int
	revealed       bool
	peers          []syncDraftPeer
	index          int
	offer          *client.PendingClipboardOffer
	ctx            context.Context
	cancel         context.CancelFunc
}

type clipboardPendingMessage struct {
	id         int
	phase      string
	peers      []syncDraftPeer
	offer      *client.PendingClipboardOffer
	declined   bool
	preview    string
	accepted   bool
	copyNotice string
	rich       clipboard.RichPendingMeta
	richOK     bool
}

func (m screen) openClipboardPending() (screen, tea.Cmd) {
	m.mode, m.choices = clipboardPendingMode, nil
	ctx, cancel := context.WithCancel(m.ctx)
	m.clipboardPending = clipboardPendingState{phase: "loading", ctx: ctx, cancel: cancel}
	m.request++
	id, state := m.request, m.state
	return m, func() tea.Msg {
		c, stop := context.WithTimeout(ctx, 4*time.Second)
		defer stop()
		raw, err := client.Call(c, state, http.MethodGet, "peers", nil)
		var rows []syncDraftPeer
		msg := clipboardPendingMessage{id: id, phase: "loading"}
		if err != nil || !utf8.Valid(raw) || json.Unmarshal(raw, &rows) != nil {
			return msg
		}
		seen := map[string]bool{}
		for _, p := range rows {
			if p.Name == "" || len(p.Name) > 100 || seen[p.Name] || len(p.Pin) != 64 || strings.ToLower(p.Pin) != p.Pin {
				return msg
			}
			if _, err := hex.DecodeString(p.Pin); err != nil {
				return msg
			}
			seen[p.Name] = true
		}
		msg.peers = rows
		return msg
	}
}

func (m screen) onClipboardPending(msg clipboardPendingMessage) screen {
	d := &m.clipboardPending
	if m.mode != clipboardPendingMode || m.request != msg.id || d.phase != msg.phase {
		return m
	}
	switch msg.phase {
	case "loading":
		if len(msg.peers) > 0 {
			d.phase, d.peers = "choose", msg.peers
		} else {
			d.phase, d.message = "result", "No eligible paired devices could be confirmed."
		}
	case "checking":
		if msg.offer != nil {
			d.phase, d.offer = "review", msg.offer
		} else {
			d.phase, d.message = "result", clipboardPendingUnknown
		}
	case "rich-inspecting":
		if msg.richOK {
			d.rich = msg.rich
			d.destination = ""
			d.phase = "rich-meta"
			d.offset = 0
		} else {
			d.phase = "review"
			d.message = "Exact rich metadata unavailable. No content consumed."
		}
	case "rich-accepting":
		d.phase, d.message = "result", msg.copyNotice
	case "accepting":
		if msg.accepted {
			d.phase, d.preview, d.revealed = "accepted", msg.preview, false
		} else {
			d.phase, d.message = "result", "Acceptance was not confirmed. The offer may have been consumed."
		}
	case "copying":
		d.phase, d.message = "copy-result", msg.copyNotice
	case "declining":
		d.phase, d.offer = "result", nil
		if msg.declined {
			d.message = "Declined the checked clipboard offer."
		} else {
			d.message = "Decline was not confirmed. No pull was attempted."
		}
	}
	return m
}

// Render the entire reviewed identity or don't allow the action. Quoted ASCII
// can wrap safely, without terminal escapes or hiding any fingerprint digits.
func (m screen) clipboardPendingIdentity() ([]string, bool) {
	d := m.clipboardPending
	if d.index < 0 || d.index >= len(d.peers) || m.width < 42 || m.height < 10 {
		return nil, false
	}
	p := d.peers[d.index]
	label := strconv.QuoteToASCII(p.Name)
	if d.offer != nil {
		label = d.offer.PeerLabel()
		if label == "" {
			return nil, false
		}
	}
	width := m.width - 2
	out := []string{}
	for _, value := range []string{"Paired device: " + label, "Fingerprint: " + p.Pin} {
		for len(value) > width {
			out = append(out, value[:width])
			value = value[width:]
		}
		out = append(out, value)
	}
	extra := 8
	if d.phase == "review" {
		extra = 10
		if d.message != "" {
			extra++
		}
	}
	return out, len(out)+extra <= m.height
}

func (m screen) clipboardPendingKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.clipboardPending
	if k.Alt || k.Paste && d.phase != "rich-path" {
		return m, nil
	}
	if !k.Paste {
		switch k.String() {
		case "esc", "ctrl+c":
			if d.cancel != nil {
				d.cancel()
			}
			m.request++
			m.clipboardPending = clipboardPendingState{}
			m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
			if k.String() == "ctrl+c" {
				return m, tea.Quit
			}
			return m, nil
		}
	}
	switch d.phase {
	case "choose":
		switch k.String() {
		case "down", "j":
			if d.index+1 < len(d.peers) {
				d.index++
			}
		case "up", "k":
			if d.index > 0 {
				d.index--
			}
		case "enter":
			if _, fits := m.clipboardPendingIdentity(); fits {
				d.phase = "check"
			}
		}
	case "check":
		if k.String() == "n" {
			d.phase = "choose"
			return m, nil
		}
		if k.String() == "enter" {
			if _, fits := m.clipboardPendingIdentity(); !fits {
				return m, nil
			}
			d.phase = "checking"
			m.request++
			id, ctx, state, p := m.request, d.ctx, m.state, d.peers[d.index]
			return m, func() tea.Msg {
				c, stop := context.WithTimeout(ctx, 8*time.Second)
				defer stop()
				return clipboardPendingMessage{id: id, phase: "checking", offer: client.CheckClipboardPendingPinned(c, state, p.Name, p.Pin)}
			}
		}
	case "rich-meta", "rich-review":
		rows, ok := m.pendingRichRows()
		if !ok {
			return m, nil
		}
		last := max(0, len(rows)-m.pendingRichHeight())
		switch k.String() {
		case "j", "down":
			d.offset = min(last, d.offset+1)
		case "k", "up":
			d.offset = max(0, d.offset-1)
		case "pgdown":
			d.offset = min(last, d.offset+m.pendingRichHeight())
		case "pgup":
			d.offset = max(0, d.offset-m.pendingRichHeight())
		case "n":
			d.phase, d.offset = "review", 0
		case "enter":
			if d.phase == "rich-meta" && d.offset == last {
				d.offset = 0
				if d.rich.Format == "png" {
					d.phase = "rich-path"
				} else {
					d.phase = "rich-review"
				}
			}
		case "y":
			if d.phase != "rich-review" || d.offset != last || d.offer == nil || k.Type != tea.KeyRunes || len(k.Runes) != 1 {
				return m, nil
			}
			offer, meta, path := d.offer, d.rich, d.destination
			d.offer, d.phase = nil, "rich-accepting"
			m.request++
			id, ctx := m.request, d.ctx
			return m, func() tea.Msg {
				c, stop := context.WithTimeout(ctx, 12*time.Second)
				defer stop()
				notice := "Acceptance unconfirmed. Offer may have been consumed; do not retry blindly."
				if meta.Format == "png" {
					e := offer.SaveRichPNG(c, meta, path)
					if e == nil {
						notice = "Exact checked PNG saved without overwrite."
					} else if errors.Is(e, client.ErrCheckedRichPNGPreflight) {
						notice = "Destination unavailable. No offer requested."
					}
				} else if offer.AcceptRichReference(c, meta) {
					notice = "Exact checked reference accepted. No file transferred."
				}
				return clipboardPendingMessage{id: id, phase: "rich-accepting", copyNotice: notice}
			}
		}
	case "rich-path":
		switch k.Type {
		case tea.KeyEnter:
			if !k.Paste && d.destination != "" {
				d.phase, d.offset = "rich-review", 0
			}
		case tea.KeyCtrlU:
			if !k.Paste {
				d.destination = ""
			}
		case tea.KeyBackspace:
			if len(d.destination) > 0 && !k.Paste {
				_, n := utf8.DecodeLastRuneInString(d.destination)
				d.destination = d.destination[:len(d.destination)-n]
			}
		case tea.KeyRunes, tea.KeySpace:
			value := string(k.Runes)
			if k.Type == tea.KeySpace {
				value = " "
			}
			if len(d.destination)+len(value) <= 4096 && utf8.ValidString(value) && !strings.ContainsAny(value, "\x00\r\n") {
				d.destination += value
			} else {
				d.destination = ""
			}
		}
	case "accepted":
		if k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] == 'p' && m.width >= 42 && m.height >= 10 {
			d.revealed = true
		}
	case "copy-review":
		if k.String() == "n" || k.String() == "enter" {
			d.phase = "review"
			return m, nil
		}
		if k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] == 'y' {
			if _, fits := m.clipboardPendingIdentity(); !fits || d.offer == nil {
				return m, nil
			}
			offer := d.offer
			d.offer, d.phase = nil, "copying"
			m.request++
			id, ctx, preflight := m.request, d.ctx, m.clipboardWriterPreflight
			if preflight == nil {
				preflight = client.PreflightClipboardTextWriter
			}
			return m, func() tea.Msg {
				result := client.CopyCheckedClipboard(ctx, offer, preflight)
				return clipboardPendingMessage{id: id, phase: "copying", copyNotice: clipboardCopyNotice(result)}
			}
		}
	case "accept-review":
		if k.String() == "n" || k.String() == "enter" {
			d.phase = "review"
			return m, nil
		}
		if k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] == 'y' {
			if _, fits := m.clipboardPendingIdentity(); !fits || d.offer == nil {
				return m, nil
			}
			offer := d.offer
			d.offer, d.phase = nil, "accepting"
			m.request++
			id, ctx := m.request, d.ctx
			return m, func() tea.Msg {
				c, stop := context.WithTimeout(ctx, 8*time.Second)
				defer stop()
				text, ok := offer.AcceptText(c)
				msg := clipboardPendingMessage{id: id, phase: "accepting", accepted: ok}
				if ok {
					msg.preview = clipboardTerminalExcerpt(text)
				}
				return msg
			}
		}
	case "review":
		if k.String() == "r" && d.offer != nil {
			if _, fits := m.clipboardPendingIdentity(); !fits {
				return m, nil
			}
			d.phase, d.message = "rich-inspecting", ""
			m.request++
			id, ctx, offer := m.request, d.ctx, d.offer
			return m, func() tea.Msg {
				c, stop := context.WithTimeout(ctx, 8*time.Second)
				defer stop()
				meta, ok := offer.InspectRich(c)
				return clipboardPendingMessage{id: id, phase: "rich-inspecting", rich: meta, richOK: ok}
			}
		}
		if k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] == 'c' {
			if _, fits := m.clipboardPendingIdentity(); fits && d.offer != nil {
				d.phase = "copy-review"
			}
			return m, nil
		}
		if k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] == 'a' {
			if _, fits := m.clipboardPendingIdentity(); fits && d.offer != nil {
				d.phase = "accept-review"
			}
			return m, nil
		}
		if k.String() == "n" || k.String() == "enter" {
			d.offer = nil
			d.phase, d.message = "result", "Canceled. No clipboard content was pulled."
			return m, nil
		}
		if k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] == 'y' {
			if _, fits := m.clipboardPendingIdentity(); !fits || d.offer == nil {
				return m, nil
			}
			offer := d.offer
			d.offer, d.phase = nil, "declining"
			m.request++
			id, ctx := m.request, d.ctx
			return m, func() tea.Msg {
				c, stop := context.WithTimeout(ctx, 8*time.Second)
				defer stop()
				return clipboardPendingMessage{id: id, phase: "declining", declined: offer.Decline(c)}
			}
		}
	}
	return m, nil
}

func (m screen) pendingRichRows() ([]string, bool) {
	d := m.clipboardPending
	if d.offer == nil || m.width < 42 || m.height < 10 {
		return nil, false
	}
	values := []string{"Paired device: " + d.offer.PeerLabel(), "Fingerprint: " + d.offer.PeerFingerprint(), "Format: " + d.rich.Format, fmt.Sprintf("Encoded bytes: %d", d.rich.Size), "Digest: " + d.rich.Digest}
	if d.rich.Format == "png" {
		values = append(values, fmt.Sprintf("Dimensions: %d x %d", d.rich.Width, d.rich.Height))
		if d.phase == "rich-review" {
			values = append(values, "Save to new file: "+strconv.QuoteToASCII(d.destination), "Existing files are never replaced.")
		}
	} else {
		values = append(values, "Reference: "+strconv.QuoteToASCII(d.rich.Name), fmt.Sprintf("Advertised file size: %d bytes", d.rich.SizeBytes), "Metadata only; digest is not the file-content digest. No file requested.")
	}
	values = append(values, "Exact checked generation only. No text fallback or OS clipboard.")
	return pendingRichWrapRows(values, m.width), true
}

func (m screen) clipboardPendingView() string {
	d := m.clipboardPending
	var b strings.Builder
	b.WriteString(m.fit(clipboardPendingMode) + "\n\n")
	switch d.phase {
	case "rich-inspecting":
		b.WriteString("Checking exact rich metadata only...\n")
	case "rich-accepting":
		b.WriteString("Waiting for checked rich acceptance...\n")
	case "rich-path":
		b.WriteString(m.fit("Absolute path for a new PNG file:") + "\n" + m.fit(strconv.QuoteToASCII(d.destination)) + "\nEnter Review  Ctrl+U Clear\n")
	case "rich-meta", "rich-review":
		rows, ok := m.pendingRichRows()
		if !ok {
			b.WriteString("Enlarge terminal to review exact metadata.\n")
			break
		}
		height := m.pendingRichHeight()
		start := min(d.offset, max(0, len(rows)-height))
		end := min(len(rows), start+height)
		for _, r := range rows[start:end] {
			b.WriteString(m.fit(r) + "\n")
		}
		if end == len(rows) {
			if d.phase == "rich-meta" {
				if d.rich.Format == "png" {
					b.WriteString(m.fit("Enter Review PNG save  n Back") + "\n")
				} else {
					b.WriteString(m.fit("Enter Review file reference  n Back") + "\n")
				}
			} else {
				b.WriteString(m.fit("y Accept exact checked offer  n Back (default No)") + "\n")
			}
		} else {
			b.WriteString("Scroll through exact metadata\n")
		}
		if len(rows) > height {
			b.WriteString("j/k Scroll  PgUp/PgDn Page\n")
		}
	case "loading":
		b.WriteString("Reading paired devices...\n")
	case "checking":
		b.WriteString("Checking only for a pending offer...\n")
	case "declining":
		b.WriteString("Waiting for decline confirmation...\n")
	case "copying":
		b.WriteString(m.fit("Accepting and copying checked text...") + "\n")
	case "copy-result":
		for _, line := range strings.Split(d.message, "\n") {
			b.WriteString(m.fit(line) + "\n")
		}
	case "accepting":
		b.WriteString("Waiting for exact offer acceptance...\n")
	case "accepted":
		b.WriteString(m.fit("Accepted as literal text. No OS clipboard.") + "\n")
		if d.revealed {
			width := m.width - 2
			remaining := d.preview
			if width >= 40 && m.height >= 10 {
				for row := 0; remaining != "" && row < m.height-6; row++ {
					n := min(width, len(remaining))
					b.WriteString(remaining[:n] + "\n")
					remaining = remaining[n:]
				}
				if remaining != "" {
					b.WriteString("Enlarge for the full bounded preview.\n")
				}
			} else {
				b.WriteString("Enlarge to see the bounded preview.\n")
			}
		} else {
			b.WriteString("p Reveal a bounded preview\n")
		}
	case "result":
		b.WriteString(m.fit(d.message) + "\n")
	case "choose", "check", "review", "accept-review", "copy-review":
		if identity, fits := m.clipboardPendingIdentity(); fits {
			for _, line := range identity {
				b.WriteString(line + "\n")
			}
			switch d.phase {
			case "choose":
				b.WriteString("\n↑/↓ Choose a peer  Enter Review\n")
			case "check":
				b.WriteString("\nNo content will be read.\nEnter Check now  n Back\n")
			case "review":
				if d.message != "" {
					b.WriteString(m.fit(d.message) + "\n")
				}
				b.WriteString("\nPending offer confirmed for this peer.\na Review Accept text\nc Review Copy text\nr Inspect checked PNG / file reference\ny Decline only this offer  n Cancel\n")
			case "copy-review":
				b.WriteString("\nConsumes only the checked offer.\nReplaces the local OS clipboard.\ny Copy text   n Back\n")
			case "accept-review":
				b.WriteString("\nConsumes only the checked offer.\nNo OS clipboard. Never opens links.\ny Accept as literal text  n Back\n")
			}
		} else {
			b.WriteString("Enlarge terminal to review the peer.\n")
		}
	}
	b.WriteString(m.fit("Esc Close") + "\n")
	return b.String()
}

func clipboardCopyNotice(result client.CheckedClipboardCopyResult) string {
	switch result {
	case client.CheckedCopyUnavailable:
		return "Local clipboard writer unavailable.\nNo offer was pulled."
	case client.CheckedCopyCanceled:
		return "Copy did not start.\nNo offer was pulled."
	case client.CheckedCopyWriteUnconfirmed:
		return "Clipboard write was not confirmed.\nThe checked offer was consumed."
	case client.CheckedCopyWritten:
		return "Clipboard writer accepted checked text."
	default:
		return "Acceptance was not confirmed.\nThe offer may have been consumed."
	}
}

// Rich metadata and path review use escaped ASCII, bounded rows and exact
// digest/pin strings. No dependency on recipient fanout UI.
func pendingRichWrapRows(values []string, width int) []string {
	width = max(1, width-2)
	var rows []string
	for _, value := range values {
		for len(value) > width {
			rows = append(rows, value[:width])
			value = value[width:]
		}
		rows = append(rows, value)
	}
	return rows
}
func (m screen) pendingRichHeight() int { return max(1, m.height-6) }
