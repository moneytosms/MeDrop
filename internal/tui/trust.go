package tui

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

type receivePermissions struct {
	Files     bool `json:"files"`
	Text      bool `json:"text"`
	Clipboard bool `json:"clipboard"`
}

type trustPeer struct {
	Name        string              `json:"name"`
	Address     string              `json:"address"`
	Fingerprint string              `json:"fingerprint"`
	Endpoints   []string            `json:"endpoints,omitempty"`
	Permissions *receivePermissions `json:"permissions,omitempty"`
}

type trustReply struct {
	id    int
	peers []trustPeer
	err   error
}

type trustEditor struct {
	phase         int
	values        [3]string
	peers         []trustPeer
	working       trustPeer
	review        receivePermissions
	err           string
	blocked       []client.BlockedPeer
	blockedTarget client.BlockedPeer
	blockPage     int
	blockReturn   int
}

const (
	trustList = iota
	trustName
	trustAddress
	trustPin
	trustConfirmPair
	trustPermissions
	trustConfirmRevoke
	trustConfirmBlock
	trustBlockedLoading
	trustBlockedList
	trustConfirmUnblock
	trustBlockWorking
	trustBlockResult
)

func (m screen) beginTrust(phase int) (screen, tea.Cmd) {
	m.request++
	m.mode = "trust"
	m.page = 0
	m.trust = trustEditor{phase: phase}
	id := m.request
	if phase != trustList {
		return m, nil
	}
	return m, func() tea.Msg {
		b, err := client.Call(m.ctx, m.state, "GET", "peers", nil)
		var p []trustPeer
		if err == nil {
			err = json.Unmarshal(b, &p)
		}
		sort.Slice(p, func(i, j int) bool { return p[i].Name < p[j].Name })
		return trustReply{id, p, err}
	}
}

func (m screen) trustKey(k tea.KeyMsg) (screen, tea.Cmd) {
	if m.trust.phase >= trustConfirmBlock {
		return m.blockedTrustKey(k)
	}
	if k.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if k.Type == tea.KeyEsc {
		m.request++
		m.mode, m.title, m.body = "", "Overview", "Choose a view."
		m.page = 0
		return m, nil
	}
	t := &m.trust
	if k.Alt || (k.Paste && t.phase != trustName && t.phase != trustAddress && t.phase != trustPin) {
		return m, nil
	}
	switch t.phase {
	case trustName, trustAddress, trustPin:
		field := t.phase - trustName
		switch k.Type {
		case tea.KeyBackspace:
			v := t.values[field]
			_, n := utf8.DecodeLastRuneInString(v)
			t.values[field] = v[:len(v)-n]
		case tea.KeyRunes, tea.KeySpace:
			v := string(k.Runes)
			if k.Type == tea.KeySpace {
				v = " "
			}
			if strings.IndexFunc(v, unicode.IsControl) < 0 && len(t.values[field])+len(v) <= 512 {
				t.values[field] += v
			}
		case tea.KeyEnter:
			v := strings.TrimSpace(t.values[field])
			valid := v != "" && len(v) <= 100
			if t.phase == trustAddress {
				h, p, e := net.SplitHostPort(v)
				valid = e == nil && h != "" && p != ""
			}
			if t.phase == trustPin {
				b, e := hex.DecodeString(v)
				valid = e == nil && len(b) == 32
				v = strings.ToLower(v)
			}
			if !valid {
				t.err = "Invalid value. Check the field and retry."
				return m, nil
			}
			t.values[field] = v
			t.err = ""
			t.phase++
		}
	case trustConfirmPair:
		if k.String() == "y" && m.trustReviewFits() {
			return m.submit("peers", map[string]any{"name": t.values[0], "address": t.values[1], "fingerprint": t.values[2], "permissions": receivePermissions{}, "require_new": true})
		}
	case trustList:
		switch k.String() {
		case "j", "down":
			if m.page+1 < len(t.peers) {
				m.page++
			}
		case "k", "up":
			if m.page > 0 {
				m.page--
			}
		case "B":
			return m.openBlockedTrust()
		case "b":
			if m.page >= len(t.peers) {
				return m, nil
			}
			t.working = t.peers[m.page]
			t.phase = trustConfirmBlock
			t.blockPage = 0
		case "enter", "r":
			if m.page >= len(t.peers) {
				return m, nil
			}
			t.working = t.peers[m.page]
			if k.String() == "r" {
				t.phase = trustConfirmRevoke
				return m, nil
			}
			t.review = receivePermissions{true, true, true}
			if t.working.Permissions != nil {
				t.review = *t.working.Permissions
			}
			t.phase = trustPermissions
		}
	case trustPermissions:
		switch k.String() {
		case "f":
			t.review.Files = !t.review.Files
		case "t":
			t.review.Text = !t.review.Text
		case "c":
			t.review.Clipboard = !t.review.Clipboard
		case "enter":
			if !m.trustReviewFits() {
				return m, nil
			}
			return m.submit("peers", map[string]any{"name": t.working.Name, "fingerprint": t.working.Fingerprint, "permissions": t.review, "require_existing": true})
		}
	case trustConfirmRevoke:
		if k.String() == "y" && m.trustReviewFits() {
			return m.submit("revoke", map[string]any{"name": t.working.Name, "fingerprint": t.working.Fingerprint, "require_existing": true})
		}
	}
	return m, nil
}

func (m screen) trustView() string {
	if m.trust.phase >= trustConfirmBlock {
		return m.blockedTrustView()
	}
	t := m.trust
	var w strings.Builder
	w.WriteString(productDisplayName + " · Trusted peers\n\n")
	switch t.phase {
	case trustName, trustAddress, trustPin:
		i := t.phase - trustName
		fmt.Fprintf(&w, "%s: %q\n%s\nEnter continues.\n", []string{"Local alias", "Peer address (host:port)", "Independently verified SHA-256 fingerprint"}[i], t.values[i], t.err)
	case trustConfirmPair:
		m.renderTrustReview(&w)
	case trustList:
		for i, p := range t.peers {
			if i < m.page/14*14 || i >= m.page/14*14+14 {
				continue
			}
			mark := "  "
			if i == m.page {
				mark = "> "
			}
			fmt.Fprintf(&w, "%s%q\n", mark, p.Name)
		}
		if len(t.peers) == 0 {
			fmt.Fprintf(&w, "%q\n", t.err)
		}
		w.WriteString("Enter edits receiving permissions · r reviews revocation\nb reviews blocking · B opens blocked identities\n")
	case trustPermissions:
		m.renderTrustReview(&w)
	case trustConfirmRevoke:
		m.renderTrustReview(&w)
	}
	w.WriteString("Esc cancels/back\n")
	return w.String()
}

func (m screen) trustReviewRows() ([]string, bool) {
	width, height := m.width, m.height
	if width < 42 || height < 10 {
		return nil, false
	}
	t := m.trust
	pin := t.working.Fingerprint
	values := []string{}
	switch t.phase {
	case trustConfirmPair:
		pin = t.values[2]
		values = []string{"Pair " + strconv.QuoteToASCII(t.values[0]) + " at " + strconv.QuoteToASCII(t.values[1]) + "?", "Fingerprint: " + pin, "Compare the entire fingerprint directly with the other device.", "Receiving starts disabled.", "Press y only after verification."}
	case trustPermissions:
		values = []string{"Receiving from " + strconv.QuoteToASCII(t.working.Name), "Fingerprint: " + pin, fmt.Sprintf("[f] Files: %t", t.review.Files), fmt.Sprintf("[t] Text/URLs: %t", t.review.Text), fmt.Sprintf("[c] Clipboard: %t", t.review.Clipboard), "Enter saves. This does not change the other device's permissions."}
	case trustConfirmRevoke:
		values = []string{"Revoke " + strconv.QuoteToASCII(t.working.Name) + "?", "Fingerprint: " + pin, "Press y to remove trust."}
	default:
		return nil, false
	}
	raw, err := hex.DecodeString(pin)
	if err != nil || len(raw) != 32 {
		return nil, false
	}
	rows := []string{}
	for _, row := range values {
		for len(row) > width-2 {
			rows = append(rows, row[:width-2])
			row = row[width-2:]
		}
		rows = append(rows, row)
	}
	return rows, len(rows)+5 <= height
}
func (m screen) trustReviewFits() bool { _, ok := m.trustReviewRows(); return ok }
func (m screen) renderTrustReview(w *strings.Builder) {
	rows, ok := m.trustReviewRows()
	if !ok {
		fmt.Fprintln(w, "Enlarge terminal to review the full identity.")
		return
	}
	for _, row := range rows {
		fmt.Fprintln(w, row)
	}
}
