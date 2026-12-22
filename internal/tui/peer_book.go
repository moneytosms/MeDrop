package tui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const bookMode = "Favorites and groups"

var tuiGroupName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

type bookView struct {
	Favorites []string            `json:"favorites"`
	Groups    map[string][]string `json:"groups"`
}
type bookDraft struct {
	phase, notice, group, action string
	peers                        []syncDraftPeer
	book                         bookView
	index, offset                int
	present                      bool
	before                       map[string]string
	selected                     map[string]bool
}
type bookReply struct {
	id      int
	loading bool
	peers   []syncDraftPeer
	book    bookView
	notice  string
}

func (m screen) openBook() (screen, tea.Cmd) {
	m.request++
	m.mode, m.title, m.choices = bookMode, bookMode, nil
	m.target = choice{}
	m.peerBook = bookDraft{phase: "loading"}
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodGet, "peers", nil)
		var peers []syncDraftPeer
		fail := bookReply{id: id, loading: true, notice: "Peer book unavailable."}
		if err != nil || !utf8.Valid(raw) || json.Unmarshal(raw, &peers) != nil {
			return fail
		}
		pins := map[string]string{}
		for _, p := range peers {
			_, e := hex.DecodeString(p.Pin)
			if p.Name == "" || len(p.Name) > 100 || len(p.Pin) != 64 || e != nil || strings.ToLower(p.Pin) != p.Pin || pins[p.Name] != "" {
				return fail
			}
			pins[p.Name] = p.Pin
		}
		raw, err = client.Call(c, state, http.MethodGet, "peer-book", nil)
		var v bookView
		if err != nil || json.Unmarshal(raw, &v) != nil || len(v.Favorites) > 64 || len(v.Groups) > 64 {
			return fail
		}
		valid := func(names []string) bool {
			seen := map[string]bool{}
			for _, n := range names {
				if pins[n] == "" || seen[n] {
					return false
				}
				seen[n] = true
			}
			return len(names) <= 64
		}
		if !valid(v.Favorites) {
			return fail
		}
		for n, names := range v.Groups {
			if !tuiGroupName.MatchString(n) || len(names) == 0 || !valid(names) {
				return fail
			}
		}
		slices.SortFunc(peers, func(a, b syncDraftPeer) int { return strings.Compare(a.Name, b.Name) })
		return bookReply{id: id, loading: true, peers: peers, book: v}
	}
}
func (m screen) onBook(r bookReply) screen {
	if m.mode != bookMode || m.request != r.id {
		return m
	}
	if r.loading && r.notice == "" {
		m.peerBook.phase, m.peerBook.peers, m.peerBook.book = "favorites", r.peers, r.book
	} else {
		m.peerBook = bookDraft{phase: "result", notice: r.notice}
	}
	return m
}
func (d bookDraft) groupNames() []string {
	names := make([]string, 0, len(d.book.Groups))
	for n := range d.book.Groups {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}
func (d bookDraft) pins() map[string]string {
	out := map[string]string{}
	for _, p := range d.peers {
		out[p.Name] = p.Pin
	}
	return out
}
func (d bookDraft) newMembers() map[string]string {
	out := map[string]string{}
	for _, p := range d.peers {
		if d.selected[p.Name] {
			out[p.Name] = p.Pin
		}
	}
	return out
}
func sortedBookPins(pins map[string]string) []string {
	names := make([]string, 0, len(pins))
	for n := range pins {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}
func (d *bookDraft) selectGroup(name string, present bool) {
	d.group, d.present = name, present
	d.before = map[string]string{}
	d.selected = map[string]bool{}
	if present {
		pins := d.pins()
		for _, n := range d.book.Groups[name] {
			d.before[n] = pins[n]
			d.selected[n] = true
		}
	}
	d.index, d.offset = 0, 0
}
func (m screen) bookReviewRows() ([]string, bool) {
	d := m.peerBook
	if m.width < 42 || m.height < 10 {
		return nil, false
	}
	var values []string
	switch d.action {
	case "favorite", "unfavorite":
		if d.index < 0 || d.index >= len(d.peers) {
			return nil, false
		}
		p := d.peers[d.index]
		values = []string{"Action: " + d.action, "Peer: " + strconv.QuoteToASCII(p.Name), "Fingerprint: " + p.Pin}
	case "set-group", "remove-group":
		if !tuiGroupName.MatchString(d.group) {
			return nil, false
		}
		values = []string{"Action: " + d.action, "Group: " + strconv.QuoteToASCII(d.group)}
		if d.present {
			values = append(values, "Expected current membership:")
			for _, n := range sortedBookPins(d.before) {
				values = append(values, strconv.QuoteToASCII(n), "Fingerprint: "+d.before[n])
			}
		} else {
			values = append(values, "Expected group absent.")
		}
		if d.action == "set-group" {
			members := d.newMembers()
			if len(members) == 0 || len(members) > 64 {
				return nil, false
			}
			values = append(values, "New membership:")
			for _, n := range sortedBookPins(members) {
				values = append(values, strconv.QuoteToASCII(n), "Fingerprint: "+members[n])
			}
		} else {
			values = append(values, "Remove only this exact group; no transfer or peer removal.")
		}
	default:
		return nil, false
	}
	values = append(values, "No trust changes or transfers.")
	rows := []string{}
	for _, s := range values {
		for len(s) > m.width-2 {
			rows = append(rows, s[:m.width-2])
			s = s[m.width-2:]
		}
		rows = append(rows, s)
	}
	return rows, true
}
func (m screen) bookHeight() int { return max(1, m.height-6) }
func (m screen) submitBook() (screen, tea.Cmd) {
	d := m.peerBook
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.peerBook.phase = "working"
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		fail := bookReply{id: id, notice: "Change not confirmed. Reload before retrying; no fallback attempted."}
		payload := map[string]any{"action": d.action}
		var names []string
		var peer string
		switch d.action {
		case "favorite", "unfavorite":
			p := d.peers[d.index]
			peer = p.Name
			payload["peer"], payload["target_fingerprint"] = p.Name, p.Pin
		case "set-group", "remove-group":
			payload["group"] = d.group
			payload["expected_group"] = map[string]any{"present": d.present, "members": d.before}
			if d.action == "set-group" {
				members := d.newMembers()
				names = sortedBookPins(members)
				payload["peers"], payload["expected_members"] = names, members
			}
		default:
			return fail
		}
		raw, err := client.Call(c, state, http.MethodPost, "peer-book", payload)
		var v bookView
		if err != nil || json.Unmarshal(raw, &v) != nil || v.Favorites == nil || v.Groups == nil {
			return fail
		}
		switch d.action {
		case "favorite":
			if !slices.Contains(v.Favorites, peer) {
				return fail
			}
		case "unfavorite":
			if slices.Contains(v.Favorites, peer) {
				return fail
			}
		case "set-group":
			got := append([]string(nil), v.Groups[d.group]...)
			slices.Sort(got)
			if !slices.Equal(got, names) {
				return fail
			}
		case "remove-group":
			if _, ok := v.Groups[d.group]; ok {
				return fail
			}
		}
		return bookReply{id: id, notice: "Peer book change confirmed. No trust change or transfer."}
	}
}
func (m screen) bookKey(k tea.KeyMsg) (screen, tea.Cmd) {
	d := &m.peerBook
	if k.Alt || k.Paste && d.phase != "name" {
		return m, nil
	}
	if !k.Paste {
		switch k.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc":
			if d.phase == "working" {
				return m, nil
			}
			m.request++
			m.peerBook = bookDraft{}
			m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
			return m, nil
		}
	}
	move := func(n int) {
		switch k.String() {
		case "j", "down":
			if d.index+1 < n {
				d.index++
			}
		case "k", "up":
			if d.index > 0 {
				d.index--
			}
		}
	}
	switch d.phase {
	case "favorites":
		move(len(d.peers))
		switch k.String() {
		case "g":
			d.phase, d.index = "groups", 0
		case "f":
			if d.index < len(d.peers) {
				d.action = "favorite"
				if slices.Contains(d.book.Favorites, d.peers[d.index].Name) {
					d.action = "unfavorite"
				}
				d.phase, d.offset = "review", 0
			}
		}
	case "groups":
		names := d.groupNames()
		move(len(names))
		switch k.String() {
		case "f":
			d.phase, d.index = "favorites", 0
		case "a":
			d.phase, d.group = "name", ""
		case "s":
			if d.index >= 0 && d.index < len(names) {
				return m.openGroupSend(names[d.index])
			}
		case "enter", "r":
			if d.index < len(names) {
				name := names[d.index]
				d.selectGroup(name, true)
				if k.String() == "r" {
					d.phase, d.action = "review", "remove-group"
				} else {
					d.phase = "members"
				}
			}
		}
	case "name":
		switch k.Type {
		case tea.KeyEnter:
			if !k.Paste && tuiGroupName.MatchString(d.group) {
				if _, exists := d.book.Groups[d.group]; exists {
					d.notice = "Group exists; select it to edit."
				} else {
					d.selectGroup(d.group, false)
					d.phase, d.notice = "members", ""
				}
			}
		case tea.KeyCtrlU:
			d.group = ""
		case tea.KeyBackspace:
			if len(d.group) > 0 {
				d.group = d.group[:len(d.group)-1]
			}
		case tea.KeyRunes:
			s := string(k.Runes)
			if len(d.group)+len(s) <= 32 && !strings.ContainsFunc(s, func(r rune) bool {
				return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-')
			}) {
				d.group += s
			} else {
				d.group = ""
				d.notice = "Invalid group name cleared."
			}
		}
	case "members":
		move(len(d.peers))
		switch k.String() {
		case " ":
			if d.index < len(d.peers) {
				next := maps.Clone(d.selected)
				name := d.peers[d.index].Name
				if next[name] {
					delete(next, name)
				} else if len(next) < 64 {
					next[name] = true
				}
				d.selected = next
			}
		case "enter":
			if n := len(d.newMembers()); n > 0 && n <= 64 {
				d.phase, d.action, d.offset = "review", "set-group", 0
			}
		}
	case "review":
		rows, ok := m.bookReviewRows()
		if !ok {
			return m, nil
		}
		height := m.bookHeight()
		last := max(0, len(rows)-height)
		switch k.String() {
		case "j", "down":
			d.offset = min(d.offset+1, last)
		case "k", "up":
			d.offset = max(d.offset-1, 0)
		case "pgdown":
			d.offset = min(d.offset+height, last)
		case "pgup":
			d.offset = max(d.offset-height, 0)
		case "n", "enter":
			d.offset = 0
			if d.action == "set-group" {
				d.phase = "members"
			} else if d.action == "remove-group" {
				d.phase, d.index = "groups", 0
			} else {
				d.phase = "favorites"
			}
		case "y":
			if d.offset == last && k.Type == tea.KeyRunes && len(k.Runes) == 1 {
				return m.submitBook()
			}
		}
	}
	return m, nil
}
func (m screen) bookView() string {
	d := m.peerBook
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line(bookMode)
	if d.notice != "" {
		line(d.notice)
	}
	list := func(n int, render func(int) string) {
		height := m.bookHeight()
		start := d.index / height * height
		for i := start; i < n && i < start+height; i++ {
			mark := "  "
			if i == d.index {
				mark = "> "
			}
			line(mark + render(i))
		}
	}
	switch d.phase {
	case "loading":
		line("Reading saved peers and book…")
	case "favorites":
		if len(d.peers) == 0 {
			line("No paired peers.")
		}
		list(len(d.peers), func(i int) string {
			p := d.peers[i]
			mark := "[ ] "
			if slices.Contains(d.book.Favorites, p.Name) {
				mark = "[*] "
			}
			return mark + strconv.QuoteToASCII(p.Name)
		})
		line("j/k Navigate  f Review favorite  g Groups")
	case "groups":
		names := d.groupNames()
		if len(names) == 0 {
			line("No groups.")
		}
		list(len(names), func(i int) string {
			return fmt.Sprintf("%s (%d members)", strconv.QuoteToASCII(names[i]), len(d.book.Groups[names[i]]))
		})
		line("j/k Navigate  a New  Enter Edit  r Review remove  f Favorites")
		line("s Review send to selected group")
	case "name":
		line("New group name (letters/numbers/_/-):")
		line(strconv.QuoteToASCII(d.group))
		line("Enter Continue  Ctrl+U Clear")
	case "members":
		line("Group: " + strconv.QuoteToASCII(d.group))
		list(len(d.peers), func(i int) string {
			p := d.peers[i]
			mark := "[ ] "
			if d.selected[p.Name] {
				mark = "[x] "
			}
			return mark + strconv.QuoteToASCII(p.Name)
		})
		line(fmt.Sprintf("%d members selected; Space toggles, Enter Review", len(d.selected)))
	case "review":
		rows, ok := m.bookReviewRows()
		if !ok {
			line("Enlarge terminal to review.")
			break
		}
		height := m.bookHeight()
		start := min(d.offset, max(0, len(rows)-height))
		end := min(len(rows), start+height)
		for _, r := range rows[start:end] {
			line(r)
		}
		if end == len(rows) {
			line("y Confirm  n Back (default No)")
		} else {
			line("Scroll through reviewed identities")
		}
		if len(rows) > height {
			line("j/k Scroll  PgUp/PgDn Page")
		}
	case "working":
		line("Submitting reviewed change once…")
		return b.String()
	}
	line("Esc Back")
	return b.String()
}
