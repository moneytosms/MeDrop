package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	homeUndoWindow       = 6 * time.Second
	medropInstallUnix    = "curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh -s -- --cli"
	medropInstallWindows = "irm https://moneytosms.github.io/MeDrop/install.ps1 | iex"
	medropPhoneURL       = "moneytosms.github.io/MeDrop"
)

// homeUndo is one hide action. "u" brings its files back until until.
type homeUndo struct {
	seq   int
	items []homeReceived
	until time.Time
}

type homeUndoMsg struct {
	seq int
}

// personLabel is what a device is called on screen: its label, else its own name.
func personLabel(p homePeer) string {
	if label := cleanText(p.Label); label != "" {
		return label
	}
	return cleanText(p.Name)
}

func (m homeModel) muted(s string) string {
	if !m.color {
		return s
	}
	return "\x1b[2m" + s + "\x1b[0m"
}

// fitFooter joins the key hints that fit, in order, and always ends with last.
func fitFooter(items []string, last string, width int) string {
	line := ""
	for _, item := range items {
		next := item
		if line != "" {
			next = line + "  " + item
		}
		if displayWidth(next)+2+displayWidth(last) > width {
			continue
		}
		line = next
	}
	if line == "" {
		return last
	}
	return line + "  " + last
}

func (m homeModel) openRename(self bool, peer homePeer, current string) homeModel {
	m.actionErr = ""
	m.renameSelf = self
	m.targetPeer = peer
	m.input = current
	m.renameFrom = current
	m.prompt = promptRename
	return m
}

func (m homeModel) handleRenameKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.labelBusy {
		return m, nil
	}
	if !k.Paste && !k.Alt {
		switch k.String() {
		case "esc":
			m.closePrompt()
			m.actionErr = ""
			return m, nil
		case "ctrl+u":
			m.input = ""
			return m, nil
		case "backspace":
			if len(m.input) > 0 {
				_, size := utf8.DecodeLastRuneInString(m.input)
				m.input = m.input[:len(m.input)-size]
			}
			return m, nil
		case "enter":
			value := strings.TrimSpace(m.input)
			// Saving the same name again changes nothing, so it does not pin a nickname.
			if value == strings.TrimSpace(m.renameFrom) {
				m.closePrompt()
				m.actionErr = ""
				return m, nil
			}
			m.labelBusy = true
			m.actionErr = ""
			if m.renameSelf {
				return m, m.postAction("self-name", "", "self/name", map[string]string{"name": value}, false)
			}
			peer := m.targetPeer
			return m, m.postAction("label", "", "peers/label", map[string]string{
				"peer":        peer.Name,
				"fingerprint": peer.Fingerprint,
				"label":       value,
			}, false)
		}
	}
	if text := printableInput(k); text != "" {
		m.input += text
	}
	return m, nil
}

func (m homeModel) renderRenameBody(width int) []string {
	title := "Name this device"
	if !m.renameSelf {
		title = "Rename " + personLabel(m.targetPeer)
	}
	return []string{"", m.accent(truncateWidth(title, width)), inputLine(m.input, width)}
}

// hideReceived hides every file of the rows, one call per file.
func (m homeModel) hideReceived(items []homeReceived) (homeModel, tea.Cmd) {
	m.actionErr = ""
	cmds := make([]tea.Cmd, 0, len(items)+1)
	for _, item := range items {
		cmds = append(cmds, m.postAction("dismiss", "", "inbox/dismiss", map[string]string{
			"transfer_key":    item.TransferKey,
			"expected_digest": item.Digest,
		}, false))
	}
	var undo tea.Cmd
	m, undo = m.armUndo(items)
	return m, tea.Batch(append(cmds, undo)...)
}

// clearReceived hides the whole received list in one call. Files stay where they are.
func (m homeModel) clearReceived() (homeModel, tea.Cmd) {
	if len(m.view.Received) == 0 {
		return m, nil
	}
	m.actionErr = ""
	var undo tea.Cmd
	m, undo = m.armUndo(m.view.Received)
	return m, tea.Batch(m.postAction("clear", "", "inbox/clear", map[string]any{}, false), undo)
}

func (m homeModel) armUndo(items []homeReceived) (homeModel, tea.Cmd) {
	m.undoSeq++
	seq := m.undoSeq
	m.undo = append(m.undo, homeUndo{seq: seq, items: slices.Clone(items), until: m.clock().Add(homeUndoWindow)})
	return m, tea.Tick(homeUndoWindow, func(time.Time) tea.Msg {
		return homeUndoMsg{seq: seq}
	})
}

func (m homeModel) canUndo() bool {
	now := m.clock()
	for _, u := range m.undo {
		if now.Before(u.until) {
			return true
		}
	}
	return false
}

// restoreHidden brings back everything hidden in the last six seconds.
func (m homeModel) restoreHidden() (homeModel, tea.Cmd) {
	now := m.clock()
	var items []homeReceived
	for _, u := range m.undo {
		if now.Before(u.until) {
			items = append(items, u.items...)
		}
	}
	m.undo = nil
	if len(items) == 0 {
		return m, nil
	}
	m.actionErr = ""
	cmds := make([]tea.Cmd, 0, len(items))
	for _, item := range items {
		cmds = append(cmds, m.postAction("restore", "", "inbox/restore", map[string]string{
			"transfer_key":    item.TransferKey,
			"expected_digest": item.Digest,
		}, true))
	}
	return m, tea.Batch(cmds...)
}

// waitingSyncAsks counts folder requests still waiting, not the one being answered.
func (m homeModel) waitingSyncAsks() int {
	n := len(m.view.SyncAsks)
	if m.prompt == promptFolder && n > 0 {
		n--
	}
	return n
}

func (m homeModel) showingSyncAsk() bool {
	return m.hasView && len(m.view.SyncAsks) > 0 && !m.showingPairing() && !m.showingIncoming() && !m.typing()
}

func (m *homeModel) syncAskGuard() {
	if len(m.view.SyncAsks) == 0 {
		m.syncAskID = ""
		m.syncAskReadyAt = time.Time{}
		return
	}
	id := m.view.SyncAsks[0].ID
	if id != m.syncAskID {
		m.syncAskID = id
		m.syncAskReadyAt = m.clock().Add(homeConfirmGuard)
		m.syncAskBusyID = ""
	}
}

func syncAskDescription(ask homeSyncAsk) string {
	who := cleanText(ask.Label)
	if who == "" {
		who = cleanText(ask.Peer)
	}
	if who == "" {
		who = "Someone"
	}
	name := cleanText(ask.Name)
	if name == "" {
		return fmt.Sprintf("%s wants to keep a folder in sync here", who)
	}
	return fmt.Sprintf("%s wants to keep '%s' in sync here", who, name)
}

func (m homeModel) renderSyncAskBody(width int) []string {
	lines := []string{"", m.accent(truncateWidth("Folder request", width))}
	lines = append(lines, wrapWidth(syncAskDescription(m.view.SyncAsks[0]), width)...)
	lines = append(lines, "")
	lines = append(lines, truncateWidth("y  Allow", width))
	lines = append(lines, truncateWidth("n  Not now", width))
	return lines
}

func (m homeModel) handleSyncAskKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.Paste || k.Alt || m.syncAskBusyID != "" {
		return m, nil
	}
	ask := m.view.SyncAsks[0]
	// Enter never answers, and a key held from before the request appeared is ignored.
	if ask.ID == "" || ask.ID != m.syncAskID || m.clock().Before(m.syncAskReadyAt) {
		return m, nil
	}
	switch k.String() {
	case "y":
		m.actionErr = ""
		m.prompt = promptFolder
		m.targetAsk = ask
		m.input = ""
		return m, nil
	case "n":
		m.syncAskBusyID = ask.ID
		m.actionErr = ""
		return m, m.postAction("sync-answer", ask.ID, "sync/answer", map[string]any{
			"id":     ask.ID,
			"accept": false,
		}, false)
	}
	return m, nil
}

func (m homeModel) handleFolderKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.syncAskBusyID != "" {
		return m, nil
	}
	if !k.Paste && !k.Alt {
		switch k.String() {
		case "esc":
			m.closePrompt()
			m.actionErr = ""
			return m, nil
		case "ctrl+u":
			m.input = ""
			return m, nil
		case "backspace":
			if len(m.input) > 0 {
				_, size := utf8.DecodeLastRuneInString(m.input)
				m.input = m.input[:len(m.input)-size]
			}
			return m, nil
		case "enter":
			raw := strings.TrimSpace(m.input)
			if raw == "" {
				m.actionErr = "Enter a folder path"
				return m, nil
			}
			root, err := resolveSendPath(raw)
			if err != nil {
				m.actionErr = "Could not resolve that path"
				return m, nil
			}
			ask := m.targetAsk
			m.syncAskBusyID = ask.ID
			m.actionErr = ""
			return m, m.postAction("sync-answer", ask.ID, "sync/answer", map[string]any{
				"id":     ask.ID,
				"accept": true,
				"root":   root,
			}, false)
		}
	}
	if text := printableInput(k); text != "" {
		m.input += text
	}
	return m, nil
}

func (m homeModel) renderFolderBody(width int) []string {
	title := "Choose a folder"
	if name := cleanText(m.targetAsk.Name); name != "" {
		title = "Which folder for '" + name + "'?"
	}
	return []string{"", m.accent(truncateWidth(title, width)), "", inputLine(m.input, width)}
}

func (m homeModel) renderTailnetRow(t homeTailnet, selected bool, width int) string {
	prefix := "  "
	if selected {
		prefix = "> "
	}
	line := truncateWidth(prefix+cleanText(t.Name)+", needs MeDrop", width)
	if selected {
		return m.accent(line)
	}
	return m.muted(line)
}

// renderInstallBody shows the install command for a tailnet device that has no MeDrop yet.
func (m homeModel) renderInstallBody(width int) []string {
	t := m.targetTailnet
	lines := []string{"", m.accent(truncateWidth(cleanText(t.Name)+", needs MeDrop", width)), ""}
	if t.Device == "phone" || t.Device == "tablet" {
		lines = append(lines, truncateWidth("Open this in its browser:", width))
		return append(lines, wrapWidth(medropPhoneURL, width)...)
	}
	cmd := medropInstallUnix
	if strings.EqualFold(t.OS, "windows") {
		cmd = medropInstallWindows
	}
	lines = append(lines, truncateWidth("Run this on it:", width))
	return append(lines, wrapWidth(cmd, width)...)
}
