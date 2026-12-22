package tui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func (m screen) openOneCreateDraft() (screen, tea.Cmd) {
	m, cmd := m.openSyncDraft()
	m.syncDraft.oneCreate = true
	return m, cmd
}

func (m screen) runOneCreateDraft() (screen, tea.Cmd) {
	d := m.syncDraft
	if !d.oneCreate || d.phase != "confirm" || d.index < 0 || d.index >= len(d.peers) {
		return m, nil
	}
	p := d.peers[d.index]
	q := client.SyncCreateReviewRequest{Peer: p.Name, Pin: p.Pin, Grant: d.grant, Source: d.source, Name: d.createName}
	m.request++
	m.syncDraft.phase, m.syncDraft.notice = "working", ""
	id, state, ctx := m.request, m.state, m.ctx
	return m, func() tea.Msg {
		got, err := client.ReviewSyncCreate(ctx, state, q)
		if err != nil {
			return syncDraftResult{id: id, notice: "Could not verify destination absence under that grant. No file was sent."}
		}
		return syncDraftResult{id: id, notice: fmt.Sprintf(
			"Destination absent at the time of check.\nSource metadata: %d bytes.\nObserved: %s\nSource content was not verified.\nNo file sent. No destination reserved.",
			*got.Size, got.Observed.UTC().Format(time.RFC3339))}
	}
}

func validTUIcopyBasename(n string) bool {
	return n != "" && !strings.HasPrefix(n, ".") && !strings.ContainsAny(n, "/\\:\x00<>\"|?*") && strings.TrimRight(n, " .") == n
}
func (m screen) oneCreateKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.syncDraft
	if k.Alt {
		return m, nil
	}
	if d.phase == "confirm" || d.phase == "result" {
		if k.Paste {
			return m, nil
		}
		rows, height := m.oneCreateRows(), m.oneCreateHeight()
		last := max(0, len(rows)-height)
		d.createPage = min(d.createPage, last)
		switch k.String() {
		case "n":
			if d.phase == "confirm" && d.applyCreate != nil && d.applyCreate.suggestedSize != nil {
				return m.finishApplyCreate("Canceled. No file was sent."), nil
			}
			if d.phase == "confirm" {
				d.phase, d.createPage = "source", 0
				d.copyAs, d.createAs = false, ""
			}
		case "j", "down":
			d.createPage = min(d.createPage+1, last)
		case "k", "up":
			d.createPage = max(d.createPage-1, 0)
		case "pgdown":
			d.createPage = min(d.createPage+height, last)
		case "pgup":
			d.createPage = max(d.createPage-height, 0)
		case "y":
			if d.phase == "confirm" && d.createPage >= last &&
				k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] == 'y' {
				if d.applyCreate != nil {
					if !m.applyCreateFits() {
						return m, nil
					}
					return m.prepareApplyCreate()
				}
				return m.runOneCreateDraft()
			}
		}
		return m, nil
	}
	field, limit := &d.source, 4096
	if d.phase == "basename" {
		field, limit = &d.createName, 240
	} else if d.phase == "destination" {
		field, limit = &d.createAs, 240
	}
	switch k.Type {
	case tea.KeyCtrlR:
		if !k.Paste && d.phase == "basename" && d.applyCreate != nil && validTUIcopyBasename(d.createName) {
			d.copyAs, d.createAs, d.phase, d.notice = true, "", "destination", ""
		}
	case tea.KeyCtrlU:
		*field = ""
	case tea.KeyBackspace, tea.KeyCtrlH:
		if len(*field) > 0 {
			_, n := utf8.DecodeLastRuneInString(*field)
			*field = (*field)[:len(*field)-n]
		}
	case tea.KeySpace, tea.KeyRunes:
		add := string(k.Runes)
		if k.Type == tea.KeySpace {
			add = " "
		}
		if utf8.ValidString(add) && len(*field)+len(add) <= limit &&
			!strings.ContainsFunc(add, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
			*field += add
			d.notice = ""
		}
	case tea.KeyEnter:
		if k.Paste {
			return m, nil
		}
		if d.phase == "source" {
			if !filepath.IsAbs(d.source) || filepath.Clean(d.source) != d.source || filepath.Dir(d.source) == d.source {
				d.notice = "Use a clean absolute local folder."
				break
			}
			d.phase, d.notice = "basename", ""
		} else {
			n := d.createName
			if d.phase == "destination" {
				n = d.createAs
			}
			if !validTUIcopyBasename(n) {
				d.notice = "Enter one file name, not a nested or hidden path."
				break
			}
			if d.phase == "destination" {
				if !d.copyAs || n == d.createName {
					d.notice = "Choose a different new destination basename."
					break
				}
			} else {
				d.copyAs, d.createAs = false, ""
			}

			d.phase, d.notice, d.createPage = "confirm", "", 0
		}
	}
	return m, nil
}

func (m screen) oneCreateHeight() int {
	if m.height > 0 {
		return max(1, m.height-5)
	}
	return 16
}

func (m screen) oneCreateRows() []string {
	d := m.syncDraft
	var details []string
	switch {
	case d.phase == "apply-review":
		details = m.applyCreateDetails()
	case d.phase == "result":
		details = strings.Split(d.notice, "\n")
	case d.index < 0 || d.index >= len(d.peers):
		details = []string{"No paired recipient selected."}
	default:
		p := d.peers[d.index]
		if d.applyCreate != nil {
			details = m.applyCreateDetails()
			break
		}
		details = []string{"Recipient: " + strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Pin,
			"Grant: " + strconv.QuoteToASCII(d.grant), "Local folder: " + strconv.QuoteToASCII(d.source),
			"One file: " + strconv.QuoteToASCII(d.createName), "Checks only destination-name availability.",
			"No file will be sent or destination reserved."}
	}
	width := m.width
	if width <= 0 {
		width = 80
	}
	var rows []string
	for _, line := range details {
		for len(line) > width {
			rows = append(rows, line[:width])
			line = line[width:]
		}
		rows = append(rows, line)
	}
	return rows
}

func (m screen) oneCreateView() string {
	d := m.syncDraft
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	if d.applyCreate != nil {
		if d.copyAs {
			line("Review and create alternate copy")
		} else {
			line("Review and create one file")
		}
	} else {
		line("Check one new file")
	}
	if d.notice != "" && d.phase != "result" {
		line(d.notice)
	}
	field := func(v string) {
		q := strconv.QuoteToASCII(v)
		if n := m.width - 5; n > 0 && len(q) > n {
			q = "..." + q[len(q)-n:]
		}
		line("> " + q)
	}
	switch d.phase {
	case "loading":
		line("Reading paired devices...")
	case "choose":
		if d.index < len(d.peers) {
			line("Device: " + strconv.QuoteToASCII(d.peers[d.index].Name))
		}
		line("j/k Choose  Enter Select")
	case "grant":
		line("Grant supplied by recipient:")
		field(d.grant)
		line("Enter Continue")
	case "source":
		line("Absolute local source folder:")
		field(d.source)
		line("Enter Continue  ctrl+u Clear")
	case "basename":
		line("One file at the folder root:")
		field(d.createName)
		line("Enter Review  ctrl+u Clear")
		if d.applyCreate != nil {
			line("ctrl+r New alternate copy name")
		}
	case "destination":
		line("New recipient basename (never replaces):")
		field(d.createAs)
		line("Enter Review  ctrl+u Clear")
	case "confirm", "apply-review", "result":
		if d.applyCreate != nil && d.phase != "result" && !m.applyCreateFits() {
			line("Enlarge terminal to review.")
			break
		}
		rows, height := m.oneCreateRows(), m.oneCreateHeight()
		start := min(d.createPage, max(0, len(rows)-height))
		end := min(len(rows), start+height)
		for _, row := range rows[start:end] {
			line(row)
		}
		if d.phase == "confirm" {
			if end == len(rows) {
				if d.applyCreate != nil {
					if d.applyCreate.suggestedSize != nil {
						line("y Prepare  n Cancel")
					} else {
						line("y Prepare  n Edit")
					}
				} else {
					line("y Check  n Edit")
				}
			} else {
				line("Scroll to review")
			}
		}
		if d.phase == "apply-review" {
			if end == len(rows) {
				line("y Create  n Cancel")
			} else {
				line("Scroll to review")
			}
		}
		if len(rows) > height {
			line("j/k Scroll")
		}
	case "preparing":
		line("Preparing review. No file sent.")
	case "applying":
		line("Waiting for recipient confirmation...")
		return b.String()
	case "working":
		line("Checking metadata only...")
	}
	line("esc Back")
	return b.String()
}
