package tui

import (
	"context"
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

const clipboardFormatsMode = "Clipboard format and payload preferences"

type clipboardFormats struct {
	Images, HTML, FileRefs bool
	MaxBytes               int
}
type clipboardFormatsDraft struct {
	phase, input, notice string
	before, next         clipboardFormats
	offset               int
}
type clipboardFormatsReply struct {
	id      int
	loading bool
	value   *clipboardFormats
	notice  string
}

func decodeClipboardFormats(raw []byte) *clipboardFormats {
	var out struct {
		Clipboard struct {
			Images   *bool `json:"sync_images"`
			HTML     *bool `json:"sync_html"`
			FileRefs *bool `json:"sync_file_refs"`
			MaxBytes *int  `json:"max_payload_bytes"`
		} `json:"clipboard"`
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, &out) != nil {
		return nil
	}
	v := out.Clipboard
	if v.Images == nil || v.HTML == nil || v.FileRefs == nil || v.MaxBytes == nil || *v.MaxBytes < 1 || *v.MaxBytes > clipboard.MaxPNGBytes {
		return nil
	}
	return &clipboardFormats{Images: *v.Images, HTML: *v.HTML, FileRefs: *v.FileRefs, MaxBytes: *v.MaxBytes}
}
func readClipboardFormats(ctx context.Context, state string) *clipboardFormats {
	raw, e := client.Call(ctx, state, http.MethodGet, "config", nil)
	if e != nil {
		return nil
	}
	return decodeClipboardFormats(raw)
}
func clipboardFormatChanges(a, b clipboardFormats) map[string]any {
	out := map[string]any{}
	if a.Images != b.Images {
		out["sync_images"] = b.Images
	}
	if a.HTML != b.HTML {
		out["sync_html"] = b.HTML
	}
	if a.FileRefs != b.FileRefs {
		out["sync_file_refs"] = b.FileRefs
	}
	if a.MaxBytes != b.MaxBytes {
		out["max_payload_bytes"] = b.MaxBytes
	}
	return out
}

// Compare only reviewed changed fields so an unrelated concurrent edit is
// neither overwritten nor mistaken for a conflict. The existing config API
// has no atomic compare-and-set for these settings.
func matchClipboardFormatFields(got, want clipboardFormats, patch map[string]any) bool {
	for key := range patch {
		switch key {
		case "sync_images":
			if got.Images != want.Images {
				return false
			}
		case "sync_html":
			if got.HTML != want.HTML {
				return false
			}
		case "sync_file_refs":
			if got.FileRefs != want.FileRefs {
				return false
			}
		case "max_payload_bytes":
			if got.MaxBytes != want.MaxBytes {
				return false
			}
		default:
			return false
		}
	}
	return true
}
func (m screen) openClipboardFormats() (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = clipboardFormatsMode, clipboardFormatsMode, nil
	m.clipboardFormats = clipboardFormatsDraft{phase: "loading"}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return clipboardFormatsReply{id: id, loading: true, value: readClipboardFormats(c, state)}
	}
}
func (m screen) onClipboardFormats(r clipboardFormatsReply) screen {
	if m.mode != clipboardFormatsMode || m.request != r.id {
		return m
	}
	d := &m.clipboardFormats
	if d.phase == "loading" && r.loading {
		if r.value != nil {
			d.phase, d.before, d.next = "edit", *r.value, *r.value
		} else {
			d.phase, d.notice = "result", "Clipboard preferences unavailable. No changes made."
		}
	} else if d.phase == "saving" && !r.loading {
		d.phase, d.notice = "result", r.notice
	}
	return m
}
func (m screen) clipboardFormatReviewRows() ([]string, bool) {
	d := m.clipboardFormats
	if m.width < 42 || m.height < 10 || d.before == d.next {
		return nil, false
	}
	a, b := d.before, d.next
	values := []string{"Review only the changed saved preferences."}
	if a.Images != b.Images {
		values = append(values, fmt.Sprintf("Automatic image preference: %t -> %t", a.Images, b.Images))
	}
	if a.HTML != b.HTML {
		values = append(values, fmt.Sprintf("Automatic HTML preference: %t -> %t", a.HTML, b.HTML))
	}
	if a.FileRefs != b.FileRefs {
		values = append(values, fmt.Sprintf("Automatic file-reference preference: %t -> %t", a.FileRefs, b.FileRefs))
	}
	if a.MaxBytes != b.MaxBytes {
		values = append(values, fmt.Sprintf("Payload limit: %d -> %d bytes", a.MaxBytes, b.MaxBytes), "Payload changes may end an active application-source receive session and invalidate pending automatic offers.")
	}
	values = append(values, "No ambient capture, OS clipboard access, history or target/consent changes are requested.", "Only preferences are saved; native automatic formats are not a runtime guarantee.", "Changed fields are re-read before saving; this config API is not atomic compare-and-set.")
	return clipboardFormatWrapRows(values, m.width), true
}
func (m screen) saveClipboardFormats() (screen, tea.Cmd) {
	d := m.clipboardFormats
	patch := clipboardFormatChanges(d.before, d.next)
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.clipboardFormats.phase = "saving"
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		result := clipboardFormatsReply{id: id, notice: "Preference update not confirmed. Reload before trying again."}
		current := readClipboardFormats(c, state)
		if current == nil || !matchClipboardFormatFields(*current, d.before, patch) || c.Err() != nil {
			result.notice = "Reviewed preferences changed or unavailable. Nothing saved; reload to review."
			return result
		}
		raw, e := client.Call(c, state, http.MethodPost, "config", map[string]any{"clipboard": patch})
		receipt := decodeClipboardFormats(raw)
		if e != nil || receipt == nil || !matchClipboardFormatFields(*receipt, d.next, patch) {
			return result
		}
		after := readClipboardFormats(c, state)
		if after != nil && matchClipboardFormatFields(*after, d.next, patch) {
			result.notice = "Reviewed clipboard preferences saved. No native watcher started."
		}
		return result
	}
}
func (m screen) clipboardFormatKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.clipboardFormats
	if k.Paste || k.Alt {
		return m, nil
	}
	if d.phase == "saving" {
		return m, nil
	}
	switch k.String() {
	case "esc", "ctrl+c":
		m.clipboardFormats = clipboardFormatsDraft{}
		if k.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m.loadClipboardPolicy(false)
	}
	switch d.phase {
	case "edit":
		switch k.String() {
		case "i":
			d.next.Images = !d.next.Images
		case "h":
			d.next.HTML = !d.next.HTML
		case "f":
			d.next.FileRefs = !d.next.FileRefs
		case "b":
			d.phase, d.input, d.notice = "bytes", strconv.Itoa(d.next.MaxBytes), ""
		case "enter":
			if d.before != d.next {
				d.phase, d.offset = "review", 0
			} else {
				d.notice = "No changed preferences."
			}
		}
	case "bytes":
		switch k.Type {
		case tea.KeyCtrlU:
			d.input = ""
		case tea.KeyBackspace, tea.KeyCtrlH:
			if len(d.input) > 0 {
				d.input = d.input[:len(d.input)-1]
			}
		case tea.KeyRunes:
			if len(k.Runes) == 1 && k.Runes[0] >= '0' && k.Runes[0] <= '9' && len(d.input) < 7 {
				d.input += string(k.Runes[0])
			}
		case tea.KeyEnter:
			n, e := strconv.Atoi(d.input)
			if e != nil || n < 1 || n > clipboard.MaxPNGBytes || strconv.Itoa(n) != d.input {
				d.notice = "Enter 1 to 8388608 bytes."
				return m, nil
			}
			d.next.MaxBytes = n
			d.phase, d.input, d.notice = "edit", "", ""
		}
	case "review":
		rows, ok := m.clipboardFormatReviewRows()
		if !ok {
			return m, nil
		}
		h := m.clipboardFormatReviewHeight()
		last := max(0, len(rows)-h)
		switch k.String() {
		case "j", "down":
			d.offset = min(last, d.offset+1)
		case "k", "up":
			d.offset = max(0, d.offset-1)
		case "pgdown":
			d.offset = min(last, d.offset+h)
		case "pgup":
			d.offset = max(0, d.offset-h)
		case "n", "enter":
			d.phase, d.offset = "edit", 0
		case "y":
			if d.offset == last && k.Type == tea.KeyRunes && len(k.Runes) == 1 {
				return m.saveClipboardFormats()
			}
		}
	case "result":
		if k.String() == "r" {
			return m.openClipboardFormats()
		}
	}
	return m, nil
}
func (m screen) clipboardFormatView() string {
	d := m.clipboardFormats
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(clipboardFormatsMode)
	switch d.phase {
	case "loading":
		line("Reading saved preferences only...")
	case "edit":
		line(fmt.Sprintf("i Toggle image preference: %t", d.next.Images))
		line(fmt.Sprintf("h Toggle HTML preference: %t", d.next.HTML))
		line(fmt.Sprintf("f Toggle file-reference preference: %t", d.next.FileRefs))
		line(fmt.Sprintf("b Edit payload limit: %d bytes", d.next.MaxBytes))
		line("Enter Review changes")
		if d.notice != "" {
			line(d.notice)
		}
	case "bytes":
		line("Payload bytes (1..8388608): " + d.input)
		line("Enter Stage  Ctrl+U Clear")
		if d.notice != "" {
			line(d.notice)
		}
	case "review":
		rows, ok := m.clipboardFormatReviewRows()
		if !ok {
			line("Enlarge terminal for full review.")
			break
		}
		h := m.clipboardFormatReviewHeight()
		start := min(d.offset, max(0, len(rows)-h))
		end := min(len(rows), start+h)
		for _, r := range rows[start:end] {
			line(r)
		}
		if end == len(rows) {
			line("y Save reviewed preferences  n Edit (default No)")
		} else {
			line("Scroll through the complete review")
		}
		if len(rows) > h {
			line("j/k Scroll  PgUp/PgDn Page")
		}
	case "saving":
		line("Checking and saving reviewed changes...")
		return b.String()
	case "result":
		line(d.notice)
		line("r Reload preferences")
	}
	line("Esc Clipboard policy")
	return b.String()
}

func clipboardFormatWrapRows(values []string, width int) []string {
	width = max(1, width-2)
	var rows []string
	for _, v := range values {
		for len(v) > width {
			rows = append(rows, v[:width])
			v = v[width:]
		}
		rows = append(rows, v)
	}
	return rows
}
func (m screen) clipboardFormatReviewHeight() int { return max(1, m.height-6) }
