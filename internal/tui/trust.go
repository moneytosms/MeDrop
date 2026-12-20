package tui

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"sort"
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
	phase   int
	values  [3]string
	peers   []trustPeer
	working trustPeer
	review  receivePermissions
	err     string
}

const (
	trustList = iota
	trustName
	trustAddress
	trustPin
	trustConfirmPair
	trustPermissions
	trustConfirmRevoke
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
		if k.String() == "y" {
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
			return m.submit("peers", map[string]any{"name": t.working.Name, "fingerprint": t.working.Fingerprint, "permissions": t.review, "require_existing": true})
		}
	case trustConfirmRevoke:
		if k.String() == "y" {
			return m.submit("revoke", map[string]any{"name": t.working.Name, "fingerprint": t.working.Fingerprint, "require_existing": true})
		}
	}
	return m, nil
}

func (m screen) trustView() string {
	t := m.trust
	var w strings.Builder
	w.WriteString("Device sharing · Trusted peers\n\n")
	switch t.phase {
	case trustName, trustAddress, trustPin:
		i := t.phase - trustName
		fmt.Fprintf(&w, "%s: %q\n%s\nEnter continues.\n", []string{"Local alias", "Peer address (host:port)", "Independently verified SHA-256 fingerprint"}[i], t.values[i], t.err)
	case trustConfirmPair:
		fmt.Fprintf(&w, "Pair %q at %q?\nFingerprint: %s\nCompare the entire fingerprint directly with the other device.\nReceiving starts disabled. Press y only after verification.\n", t.values[0], t.values[1], t.values[2])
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
		w.WriteString("Enter edits receiving permissions · r reviews revocation\n")
	case trustPermissions:
		fmt.Fprintf(&w, "Receiving from %q\nFingerprint: %q\n\n[f] Files: %t   [t] Text/URLs: %t   [c] Clipboard: %t\nEnter saves. This does not change the other device's permissions.\n", t.working.Name, t.working.Fingerprint, t.review.Files, t.review.Text, t.review.Clipboard)
	case trustConfirmRevoke:
		fmt.Fprintf(&w, "Revoke %q?\nFingerprint: %q\nPress y to remove trust.\n", t.working.Name, t.working.Fingerprint)
	}
	w.WriteString("Esc cancels/back\n")
	return w.String()
}
