package tui

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/skip2/go-qrcode"
)

const (
	visFixedNote = "Managed by how MeDrop was started, so this can't be changed here."
	notAvailMsg  = "This isn't available yet."
)

type visibilityChoice struct {
	mode  string
	title string
	desc  string
}

// Same words as apps/desktop/frontend/src/settings.tsx.
var visibilityChoices = []visibilityChoice{
	{client.VisibilityEveryone, "Everyone nearby", "People nearby see this device. You accept each time."},
	{client.VisibilityMine, "My devices", "Only devices you added can see it."},
	{client.VisibilityOff, "Off", "Nothing can arrive."},
}

func visibilityTitle(mode string) string {
	for _, c := range visibilityChoices {
		if c.mode == mode {
			return c.title
		}
	}
	return "Off"
}

func visibilityDesc(mode string) string {
	for _, c := range visibilityChoices {
		if c.mode == mode {
			return c.desc
		}
	}
	return ""
}

func nextVisibility(mode string, step int) string {
	idx := 0
	for i, c := range visibilityChoices {
		if c.mode == mode {
			idx = i
			break
		}
	}
	n := len(visibilityChoices)
	return visibilityChoices[(idx+step+n)%n].mode
}

// Same words as apps/desktop/frontend/src/settings.tsx remoteStatus.
func remoteStateLabel(r client.RemoteState) string {
	if !r.On {
		return "Off"
	}
	switch r.State {
	case client.RemoteReady:
		return "Ready"
	case client.RemoteBlocked:
		return "This network does not allow it"
	default:
		return "Connecting"
	}
}

func isLightTerminal() bool {
	return isLightColorFGBG(os.Getenv("COLORFGBG"))
}

func isLightColorFGBG(val string) bool {
	parts := strings.Split(strings.TrimSpace(val), ";")
	if len(parts) < 2 {
		return false
	}
	bg, err := strconv.Atoi(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil {
		return false
	}
	return bg == 7 || bg == 15
}

func friendlyFeatureError(err error) string {
	if err == nil {
		return ""
	}
	if client.IsNotAvailable(err) {
		return notAvailMsg
	}
	if client.IsUnreachable(err) {
		return "MeDrop is not running"
	}
	msg := cleanText(err.Error())
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "fixed address"):
		return visFixedNote
	case strings.Contains(lower, "device not found"), strings.Contains(lower, "404 not found"):
		return "That device is no longer nearby"
	case strings.Contains(lower, "too many active sends"), strings.Contains(lower, "429"):
		return "Too many sends at once. Try again in a moment."
	case strings.Contains(lower, "declined"):
		return "Declined"
	case strings.Contains(lower, "no answer"), strings.Contains(lower, "timeout"), strings.Contains(lower, "deadline"):
		return "No answer"
	case strings.Contains(lower, "invalid source"), strings.Contains(lower, "nothing to send"):
		return "Choose a file or enter text to send"
	}
	return homeErrorText(err)
}

// renderTerminalQR draws a half-block Unicode QR code with a quiet zone and no ANSI escapes.
// Returns (lines, true) when it fits within maxW x maxH.
func renderTerminalQR(rawURL string, maxW, maxH int, lightBG bool) ([]string, bool) {
	if rawURL == "" || maxW <= 0 || maxH <= 0 {
		return nil, false
	}
	q, err := qrcode.New(rawURL, qrcode.Low)
	if err != nil {
		return nil, false
	}
	q.DisableBorder = false
	// In skip2/go-qrcode, inverseColor=false draws light quiet-zone modules
	// with foreground ink (right for dark terminals), and inverseColor=true
	// draws dark modules with foreground ink (right for light terminals).
	inverse := lightBG
	lines := splitQRLines(q.ToSmallString(inverse))
	if fitsQR(lines, maxW, maxH) {
		return lines, true
	}
	// Fall back to a compact 2-module quiet zone so short terminals (60x20) still scan cleanly.
	q.DisableBorder = true
	lines = renderCompactQR(q.Bitmap(), 2, inverse)
	if fitsQR(lines, maxW, maxH) {
		return lines, true
	}
	lines = renderCompactQR(q.Bitmap(), 1, inverse)
	if fitsQR(lines, maxW, maxH) {
		return lines, true
	}
	return nil, false
}

func splitQRLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func fitsQR(lines []string, maxW, maxH int) bool {
	if len(lines) == 0 || len(lines) > maxH {
		return false
	}
	for _, line := range lines {
		if displayWidth(line) > maxW {
			return false
		}
	}
	return true
}

func renderCompactQR(bits [][]bool, border int, inverse bool) []string {
	if len(bits) == 0 || len(bits[0]) == 0 {
		return nil
	}
	h := len(bits) + border*2
	w := len(bits[0]) + border*2
	at := func(y, x int) bool {
		if y < 0 || x < 0 || y >= h || x >= w {
			return false
		}
		by, bx := y-border, x-border
		if by < 0 || bx < 0 || by >= len(bits) || bx >= len(bits[0]) {
			return false
		}
		return bits[by][bx]
	}
	rows := make([]string, 0, (h+1)/2)
	for y := 0; y < h; y += 2 {
		var b strings.Builder
		for x := 0; x < w; x++ {
			top := at(y, x)
			bot := false
			if y+1 < h {
				bot = at(y+1, x)
			}
			switch {
			case top == bot:
				if top != inverse {
					b.WriteByte(' ')
				} else {
					b.WriteString("█")
				}
			case top != inverse:
				b.WriteString("▄")
			default:
				b.WriteString("▀")
			}
		}
		rows = append(rows, b.String())
	}
	return rows
}

func (m homeModel) effectiveVisibility() string {
	if client.ValidVisibility(m.view.Visibility) {
		return m.view.Visibility
	}
	if m.view.Listening.On || m.view.Listening.Fixed {
		return client.VisibilityEveryone
	}
	return client.VisibilityOff
}

// localSendStatus returns progress/status for a LocalSend device in Nearby.
func (m homeModel) localSendStatus(n homeNearby) homeStatus {
	jobID := m.localSendJobs[n.ID]
	if jobID == "" {
		return homeStatus{}
	}
	for _, s := range m.view.Sending {
		if s.ID != jobID {
			continue
		}
		if isActiveSend(s) {
			progress := 0.0
			if s.Bytes > 0 {
				progress = min(float64(s.Sent)/float64(s.Bytes), 0.97)
			}
			switch s.State {
			case "sending":
				if s.Sent > 0 && s.Bytes > 0 {
					return homeStatus{note: fmt.Sprintf("%d%%", int(progress*100)), hasProgress: true, progress: progress}
				}
				return homeStatus{note: "Starting", hasProgress: true, progress: progress}
			case "asking":
				return homeStatus{note: "Waiting for a yes", hasProgress: true, progress: progress}
			case "paused":
				return homeStatus{note: "Paused", hasProgress: true, progress: progress}
			default:
				return homeStatus{note: "Waiting", hasProgress: true, progress: progress}
			}
		}
		if s.State == "done" && !m.sentHidden[s.ID] {
			return homeStatus{note: "Sent", hasProgress: true, progress: 1}
		}
		if isStoppedSend(s) {
			return homeStatus{note: sendProblemText(s), bad: true}
		}
	}
	return homeStatus{}
}

// homeSettingsState holds state for the unified Settings screen opened from home.
type homeSettingsState struct {
	cursor       int
	loadedVis    bool
	loadedRemote bool
	loadedClip   bool
	busyVis      bool
	busyRemote   bool
	busyClip     bool
	visibility   string
	visFixed     bool
	visErr       string
	remote       client.RemoteState
	remoteErr    string
	clipboard    client.SharedClipboard
	clipErr      string
}

type homeSettingsReply struct {
	seq       int
	field     string // visibility | remote | clipboard
	vis       string
	remote    client.RemoteState
	clipboard client.SharedClipboard
	err       error
}

type guestReply struct {
	seq   int
	op    string // get | open | close
	guest *client.GuestPage
	err   error
}

const (
	hsRowVisibility = iota
	hsRowRemote
	hsRowClipboard
	hsRowGuest
	hsRowReceiving
	hsRowAdvanced
	hsRowCount
)

func (m homeModel) openHomeSettings() (homeModel, tea.Cmd) {
	m.actionErr = ""
	m.prompt = promptSettings
	m.settingsSeq++
	seq := m.settingsSeq
	m.hsettings = homeSettingsState{
		visibility: m.effectiveVisibility(),
		visFixed:   m.view.Listening.Fixed,
		remote:     m.view.Remote,
	}
	if m.hsettings.remote.State == "" {
		m.hsettings.remote.State = client.RemoteOff
	}
	return m, tea.Batch(
		m.fetchVisibility(seq),
		m.fetchRemote(seq),
		m.fetchSharedClipboard(seq),
	)
}

func (m homeModel) fetchVisibility(seq int) tea.Cmd {
	ctx, state := m.ctx, m.state
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		mode, err := client.GetVisibility(c, state)
		return homeSettingsReply{seq: seq, field: "visibility", vis: mode, err: err}
	}
}

func (m homeModel) saveVisibility(seq int, mode string) tea.Cmd {
	ctx, state := m.ctx, m.state
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		got, err := client.SetVisibility(c, state, mode)
		return homeSettingsReply{seq: seq, field: "visibility", vis: got, err: err}
	}
}

func (m homeModel) fetchRemote(seq int) tea.Cmd {
	ctx, state := m.ctx, m.state
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		st, err := client.GetRemote(c, state)
		return homeSettingsReply{seq: seq, field: "remote", remote: st, err: err}
	}
}

func (m homeModel) saveRemote(seq int, on bool) tea.Cmd {
	ctx, state := m.ctx, m.state
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		st, err := client.SetRemote(c, state, on)
		return homeSettingsReply{seq: seq, field: "remote", remote: st, err: err}
	}
}

func (m homeModel) fetchSharedClipboard(seq int) tea.Cmd {
	ctx, state := m.ctx, m.state
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		cb, err := client.GetSharedClipboard(c, state)
		return homeSettingsReply{seq: seq, field: "clipboard", clipboard: cb, err: err}
	}
}

func (m homeModel) saveSharedClipboard(seq int, on bool) tea.Cmd {
	ctx, state := m.ctx, m.state
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		cb, err := client.SetSharedClipboard(c, state, on)
		return homeSettingsReply{seq: seq, field: "clipboard", clipboard: cb, err: err}
	}
}

func (m homeModel) onHomeSettingsReply(r homeSettingsReply) homeModel {
	if r.seq != m.settingsSeq {
		return m
	}
	s := &m.hsettings
	switch r.field {
	case "visibility":
		s.busyVis = false
		s.loadedVis = true
		if r.err != nil {
			s.visErr = friendlyFeatureError(r.err)
			return m
		}
		s.visErr = ""
		s.visibility = r.vis
		m.view.Visibility = r.vis
		m.view.Listening.On = r.vis != client.VisibilityOff
	case "remote":
		s.busyRemote = false
		s.loadedRemote = true
		if r.err != nil {
			s.remoteErr = friendlyFeatureError(r.err)
			return m
		}
		s.remoteErr = ""
		s.remote = r.remote
		m.view.Remote = r.remote
	case "clipboard":
		s.busyClip = false
		s.loadedClip = true
		if r.err != nil {
			s.clipErr = friendlyFeatureError(r.err)
			return m
		}
		s.clipErr = ""
		s.clipboard = r.clipboard
	}
	return m
}

func (m homeModel) handleHomeSettingsKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.Paste || k.Alt {
		return m, nil
	}
	s := &m.hsettings
	switch k.String() {
	case "esc", "q":
		m.closePrompt()
		m.actionErr = ""
		return m, nil
	case "j", "down":
		s.cursor = min(hsRowCount-1, s.cursor+1)
		return m, nil
	case "k", "up":
		s.cursor = max(0, s.cursor-1)
		return m, nil
	case "r":
		return m.openHomeSettings()
	case "left", "right", "enter", " ":
		step := 1
		if k.String() == "left" {
			step = -1
		}
		switch s.cursor {
		case hsRowVisibility:
			if s.visFixed || s.busyVis {
				if s.visFixed {
					s.visErr = visFixedNote
				}
				return m, nil
			}
			next := nextVisibility(s.visibility, step)
			s.busyVis = true
			s.visErr = ""
			return m, m.saveVisibility(m.settingsSeq, next)
		case hsRowRemote:
			if s.busyRemote {
				return m, nil
			}
			s.busyRemote = true
			s.remoteErr = ""
			return m, m.saveRemote(m.settingsSeq, !s.remote.On)
		case hsRowClipboard:
			if s.busyClip {
				return m, nil
			}
			s.busyClip = true
			s.clipErr = ""
			return m, m.saveSharedClipboard(m.settingsSeq, !s.clipboard.On)
		case hsRowGuest:
			if k.String() == "enter" || k.String() == " " {
				return m.openGuest()
			}
		case hsRowReceiving:
			if k.String() == "enter" || k.String() == " " {
				adv := screen{
					ctx:    m.ctx,
					state:  m.state,
					color:  m.color,
					width:  m.width,
					height: m.height,
				}
				next, cmd := adv.openSettings()
				m.advanced = &next
				m.closePrompt()
				return m, cmd
			}
		case hsRowAdvanced:
			if k.String() == "enter" || k.String() == " " {
				adv := screen{
					ctx:    m.ctx,
					state:  m.state,
					title:  "Overview",
					body:   "Choose a device to share with.",
					color:  m.color,
					width:  m.width,
					height: m.height,
				}
				m.advanced = &adv
				m.closePrompt()
				return m, nil
			}
		}
	}
	return m, nil
}

func (m homeModel) renderHomeSettingsBody(width int) []string {
	s := m.hsettings
	var lines []string
	lines = append(lines, m.accent(truncateWidth("Settings", width)))
	lines = append(lines, "")

	clipVal := "Off"
	if !s.loadedClip && s.clipErr == "" {
		clipVal = "Checking..."
	} else if s.clipboard.On {
		clipVal = "On"
	}
	if s.busyClip {
		clipVal = "Saving..."
	}

	visVal := visibilityTitle(s.visibility)
	if s.busyVis {
		visVal = "Saving..."
	}

	remVal := remoteStateLabel(s.remote)
	if s.busyRemote {
		remVal = "Saving..."
	}

	rows := []struct {
		label string
		value string
		hint  string
		err   string
	}{
		{"Who can send to me", visVal, visibilityDesc(s.visibility), s.visErr},
		{"Send over the internet", remVal, "Reach your devices on other networks. Files go directly and stay private.", s.remoteErr},
		{"Shared clipboard", clipVal, "Copy on one device, paste on another.", s.clipErr},
		{"Send to a phone without the app", "Open", "Show a link and QR code any phone can open.", ""},
		{"Receiving folder & rules", "Open", "Save location, duplicate names, and original dates.", ""},
		{"More tools", "Open", "Sync, pairing codes, and transfer history.", ""},
	}
	if s.visFixed {
		rows[0].hint = visFixedNote
	}

	for i, row := range rows {
		prefix := "  "
		if i == s.cursor {
			prefix = "> "
		}
		line := composeRow(prefix, row.label, row.value, width)
		if i == s.cursor {
			line = m.accent(line)
		}
		lines = append(lines, line)
		if i == s.cursor {
			if row.err != "" {
				for _, wl := range wrapWidth(row.err, max(1, width-2)) {
					lines = append(lines, "  "+wl)
				}
			} else if row.hint != "" {
				for _, wl := range wrapWidth(row.hint, max(1, width-2)) {
					lines = append(lines, m.muted("  "+wl))
				}
			}
		} else if row.err != "" {
			lines = append(lines, "  "+truncateWidth(row.err, max(1, width-2)))
		}
	}
	return lines
}

// Guest phone link ("Send to a phone without the app").

func (m homeModel) openGuest() (homeModel, tea.Cmd) {
	m.actionErr = ""
	m.prompt = promptGuest
	m.input = ""
	m.completions = nil
	m.guestBusy = false
	m.guestErr = ""
	m.guestSeq++
	seq := m.guestSeq
	ctx, state := m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		g, err := client.GetGuest(c, state)
		return guestReply{seq: seq, op: "get", guest: g, err: err}
	}
}

func (m homeModel) onGuestReply(r guestReply) homeModel {
	if r.seq != m.guestSeq {
		return m
	}
	m.guestBusy = false
	if r.err != nil {
		m.guestErr = friendlyFeatureError(r.err)
		return m
	}
	m.guestErr = ""
	switch r.op {
	case "get":
		m.view.Guest = r.guest
	case "open":
		m.view.Guest = r.guest
		m.input = ""
		m.completions = nil
	case "close":
		m.view.Guest = nil
	}
	return m
}

func (m homeModel) handleGuestKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.guestBusy {
		return m, nil
	}
	g := m.view.Guest
	if g != nil {
		if k.Paste || k.Alt {
			return m, nil
		}
		switch k.String() {
		case "esc", "q":
			m.closePrompt()
			m.guestErr = ""
			return m, nil
		case "i":
			m.guestInvert = !m.guestInvert
			return m, nil
		case "c":
			m.guestBusy = true
			m.guestErr = ""
			m.guestSeq++
			seq, ctx, state := m.guestSeq, m.ctx, m.state
			return m, func() tea.Msg {
				c, cancel := context.WithTimeout(ctx, 8*time.Second)
				defer cancel()
				err := client.CloseGuest(c, state)
				return guestReply{seq: seq, op: "close", err: err}
			}
		}
		return m, nil
	}

	if !k.Paste && !k.Alt {
		switch k.String() {
		case "esc":
			m.closePrompt()
			m.guestErr = ""
			return m, nil
		case "tab":
			m.input, m.completions = completeLocalPath(m.input)
			return m, nil
		case "ctrl+u":
			m.input = ""
			m.completions = nil
			return m, nil
		case "backspace":
			if len(m.input) > 0 {
				_, size := utf8.DecodeLastRuneInString(m.input)
				m.input = m.input[:len(m.input)-size]
				m.completions = nil
			}
			return m, nil
		case "enter":
			paths := []string{}
			raw := strings.TrimSpace(m.input)
			if raw != "" {
				abs, err := resolveSendPath(raw)
				if err != nil {
					m.guestErr = "Could not resolve that path"
					return m, nil
				}
				paths = []string{abs}
			}
			m.guestBusy = true
			m.guestErr = ""
			m.guestSeq++
			seq, ctx, state := m.guestSeq, m.ctx, m.state
			return m, func() tea.Msg {
				c, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				opened, err := client.OpenGuest(c, state, paths)
				return guestReply{seq: seq, op: "open", guest: opened, err: err}
			}
		}
	}
	if text := printableInput(k); text != "" {
		m.input += text
		m.completions = nil
	}
	return m, nil
}

func (m homeModel) renderGuestBody(width, height int) ([]string, string) {
	g := m.view.Guest
	var lines []string
	if g == nil {
		lines = append(lines, m.accent(truncateWidth("Send to a phone without the app", width)))
		lines = append(lines, wrapWidth("Leave blank to receive files, or enter a file path.", width)...)
		if m.guestErr != "" {
			lines = append(lines, wrapWidth(m.guestErr, width)...)
		}
		lines = append(lines, "")
		lines = append(lines, inputLine(m.input, width))
		if len(m.completions) > 0 {
			lines = append(lines, "")
			for i := 0; i < min(len(m.completions), 5); i++ {
				lines = append(lines, truncateWidth("  "+cleanText(m.completions[i]), width))
			}
		}
		if m.guestBusy {
			lines = append(lines, "", "Opening page...")
		}
		return lines, "tab Complete  enter Open page  esc Cancel"
	}

	status := "Waiting for a phone"
	if g.Visited {
		status = "Opened by a phone"
	}
	urlText := cleanText(g.URL)
	expiry := ""
	if !g.Expires.IsZero() {
		rem := time.Until(g.Expires)
		if rem > 0 {
			mins := int((rem + time.Minute - 1) / time.Minute)
			expiry = fmt.Sprintf("Closes in %d min", mins)
		} else {
			expiry = "Expired"
		}
	}
	filesText := "Receive only"
	if len(g.Files) > 0 {
		cleaned := make([]string, 0, len(g.Files))
		for _, f := range g.Files {
			cleaned = append(cleaned, cleanText(f))
		}
		filesText = strings.Join(cleaned, ", ")
	}

	metaLines := 3 // title + url + status/files
	if expiry != "" {
		metaLines++
	}
	if m.guestErr != "" {
		metaLines++
	}
	bodyH := max(0, height-3-len(m.noticeLines()))
	stackedAvailH := max(0, bodyH-metaLines)

	lightBG := m.lightBG
	if m.guestInvert {
		lightBG = !lightBG
	}

	// Prefer stacked layout when the terminal is tall enough; otherwise place
	// the info beside the QR code so a scannable QR fits inside 60x20.
	qrLines, ok := renderTerminalQR(g.URL, width, stackedAvailH, lightBG)
	sideBySide := false
	if !ok {
		if qLines, qOK := renderTerminalQR(g.URL, max(0, width-20), bodyH, lightBG); qOK {
			qrLines, ok, sideBySide = qLines, true, true
		}
	}

	if sideBySide {
		qrW := displayWidth(qrLines[0])
		infoW := width - qrW - 2
		var infoLines []string
		infoLines = append(infoLines, m.accent(truncateWidth("Phone link", infoW)))
		infoLines = append(infoLines, "")
		infoLines = append(infoLines, wrapWidth(urlText, infoW)...)
		infoLines = append(infoLines, "")
		infoLines = append(infoLines, wrapWidth(status, infoW)...)
		if expiry != "" {
			infoLines = append(infoLines, wrapWidth(expiry, infoW)...)
		}
		infoLines = append(infoLines, wrapWidth("Sharing: "+filesText, infoW)...)
		if m.guestErr != "" {
			infoLines = append(infoLines, wrapWidth(m.guestErr, infoW)...)
		}
		rows := max(len(qrLines), len(infoLines))
		for i := 0; i < rows; i++ {
			left := strings.Repeat(" ", qrW)
			if i < len(qrLines) {
				left = qrLines[i]
			}
			right := ""
			if i < len(infoLines) {
				right = infoLines[i]
			}
			if right == "" {
				lines = append(lines, left)
			} else {
				lines = append(lines, left+"  "+right)
			}
		}
		return lines, "c Close  i Invert QR  esc Back"
	}

	lines = append(lines, m.accent(truncateWidth("Send to a phone without the app", width)))
	if ok {
		lines = append(lines, qrLines...)
	} else {
		lines = append(lines, m.muted(truncateWidth("Make this window taller to show the QR code.", width)))
	}
	lines = append(lines, wrapWidth(urlText, width)...)
	info := status
	if expiry != "" {
		info += " · " + expiry
	}
	lines = append(lines, wrapWidth(info, width)...)
	lines = append(lines, wrapWidth("Sharing: "+filesText, width)...)
	if m.guestErr != "" {
		lines = append(lines, wrapWidth(m.guestErr, width)...)
	}
	footer := "c Close  esc Back"
	if ok {
		footer = "c Close  i Invert QR  esc Back"
	}
	return lines, footer
}
