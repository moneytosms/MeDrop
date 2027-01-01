package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"deviceshare/internal/client"
	"deviceshare/internal/discovery"
	tea "github.com/charmbracelet/bubbletea"
)

type reply struct {
	title, body string
	id          int
}
type choice struct {
	Label, Value string
	Dir          bool
	Search       string
	Pin          string
	Progress     *queueProgress
	Receipt      *client.InboxReceipt
	QueueStatus  string
}
type selection struct {
	id      int
	mode    string
	choices []choice
	err     error
}
type screen struct {
	ctx                context.Context
	state, title, body string
	page, request      int
	mode, dir, path    string
	choices            []choice
	trust              trustEditor
	settings           settingsEditor
	syncPause          syncPauseEditor
	syncDraft          syncDraft
	receiverGrant      receiverGrantDraft
	revokeGrant        grantRevokeState
	clipboardPolicy    clipboardPolicyViewState
	clipboardFormats   clipboardFormatsDraft
	archiveInbox       archiveInboxDraft
	lan                discoveryDraft
	discoveryBrowse    func(context.Context) ([]discovery.Candidate, error)
	networkProbe       networkProbeDraft
	clipboardPull      clipboardPullState
	richReceive        richReceiveDraft
	clipboardPending   clipboardPendingState
	compose            composeState
	browserShare       browserShareDraft
	sourceInbox        sourceInboxDraft
	issuer             issuerDraft
	peerBook           bookDraft
	groupSend          groupSendDraft
	pairCard           pairCardDraft
	fileApproval       fileApproval
	fileDismiss        fileDismissState
	incomingReview     incomingReviewState
	historySetting     clipboardHistorySettingState
	historyDelete      historyDeleteState
	retention          retentionState
	deviceQuery        string
	deviceSearch       bool
	width, height      int
	color              bool
	target             choice
	pendingQueue       queueConfirmation
	inboxTarget        choice
	inboxDestination   string

	clipboardWriterPreflight func() (client.ClipboardTextWriter, error)
}

func (m screen) load(route string) (screen, tea.Cmd) {
	m.request++
	m.mode = ""
	m.choices = nil
	id := m.request
	m.title = route
	m.body = "Reading…"
	m.page = 0
	return m, func() tea.Msg {
		b, e := client.Call(m.ctx, m.state, "GET", route, nil)
		if e != nil {
			return reply{route, fmt.Sprintf("%q", e.Error()), id}
		}
		var p bytes.Buffer
		if json.Indent(&p, b, "", "  ") == nil {
			b = p.Bytes()
		}
		return reply{route, string(b), id}
	}
}
func (m screen) selectFrom(mode string) (screen, tea.Cmd) {
	m.mode = mode
	m.deviceQuery, m.deviceSearch = "", false
	m.choices = nil
	m.page = 0
	m.request++
	m.title = mode
	m.body = "Reading…"
	return m, m.selectionCommand(mode, m.request)
}

func (m screen) selectionCommand(mode string, id int) tea.Cmd {
	return func() tea.Msg {
		rows := []choice{}
		if mode == "inbox" {
			entries, err := client.InboxReceipts(m.ctx, m.state)
			if err != nil {
				return selection{id, mode, nil, err}
			}
			for i := len(entries) - 1; i >= 0; i-- {
				item := entries[i]
				if item.Key != "" {
					rows = append(rows, choice{Label: item.Name + " · " + item.Sender, Value: item.Key, Receipt: &item})
				}
			}
			return selection{id, mode, rows, nil}
		}
		if mode == "files" {
			f, e := os.Open(m.dir)
			if e != nil {
				return selection{id, mode, nil, e}
			}
			defer f.Close()
			entries, e := f.ReadDir(256)
			if e != nil && e != io.EOF {
				return selection{id, mode, nil, e}
			}
			sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
			if parent := filepath.Dir(m.dir); parent != m.dir {
				rows = append(rows, choice{Label: "../", Value: parent, Dir: true})
			}
			for _, d := range entries {
				name := d.Name()
				if strings.HasPrefix(name, ".") {
					continue
				}
				info, e := d.Info()
				if e != nil || (!info.Mode().IsRegular() && !info.IsDir()) {
					continue
				}
				rows = append(rows, choice{Label: name, Value: filepath.Join(m.dir, name), Dir: info.IsDir()})
			}
		} else {
			route := "peers"
			if queueMode(mode) {
				route = "queue"
			}
			raw, e := client.Call(m.ctx, m.state, "GET", route, nil)
			if e != nil {
				return selection{id, mode, nil, e}
			}
			var data []struct {
				Name, ID, Peer, Status, Fingerprint, Address string
				Endpoints                                    []string
				Progress                                     *queueProgress
				Expires                                      *time.Time
			}
			if e = json.Unmarshal(raw, &data); e != nil {
				return selection{id, mode, nil, e}
			}
			for _, v := range data {
				if route == "peers" {
					rows = append(rows, choice{Label: v.Name, Value: v.Name, Pin: v.Fingerprint, Search: v.Address + " " + strings.Join(v.Endpoints, " ")})
				} else {
					var progress *queueProgress
					if v.Status == "sending" {
						progress = v.Progress
					}
					label := v.Status + " · " + v.Peer + " · " + v.ID
					if v.Expires != nil {
						label += " · expiry " + v.Expires.UTC().Format(time.RFC3339)
					}
					rows = append(rows, choice{Label: label, Value: v.ID, Progress: progress, QueueStatus: v.Status})
				}
			}
		}
		if mode == "devices" || mode == "choose peer" || mode == inboxForwardPeerMode {
			sort.Slice(rows, func(i, j int) bool { return rows[i].Label < rows[j].Label })
		}
		return selection{id, mode, rows, nil}
	}
}

func (m screen) submit(route string, p any) (screen, tea.Cmd) {
	m.request++
	id := m.request
	m.mode = ""
	m.choices = nil
	m.page = 0
	m.title = route
	m.body = "Submitting…"
	return m, func() tea.Msg {
		b, e := client.Call(m.ctx, m.state, "POST", route, p)
		if e != nil {
			return reply{route, fmt.Sprintf("%q", e.Error()), id}
		}
		return reply{route, string(b), id}
	}
}
func (m screen) Init() tea.Cmd { return nil }
func (m screen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch x := msg.(type) {
	case inboxForwardDone:
		if m.mode == inboxForwardWorkingMode && m.request == x.id {
			m.mode, m.title, m.body, m.page = "", "Inbox forward", "Forward queue not confirmed. Inspect transfers before retrying.", 0
			m.choices = nil
			if x.transferID != "" {
				m.body = "Forward queued: " + x.transferID + "\nOriginal retained. Check transfers for delivery."
			}
		}
		return m, nil
	case inboxDismissDone:
		if m.mode == inboxDismissWorking && m.request == x.id {
			m.mode, m.title, m.body, m.page = "", "Inbox dismissal", "Could not confirm dismissal. Refresh inbox before retrying.", 0
			m.choices = nil
			if x.confirmed {
				m.body = "Dismissed from inbox. Saved file and transfer receipt retained."
			}
		}
		return m, nil
	case queueExpiryReply:
		return m.onQueueExpiry(x), nil
	case browserQRReply:
		return m.onBrowserQRReply(x), nil
	case browserUploadPrepared:
		return m.onBrowserUploadPrepared(x), nil
	case browserTLSPrepared:
		return m.onBrowserTLSPrepared(x), nil
	case browserFilePrepared:
		return m.onBrowserFilePrepared(x), nil
	case browserShareStarted:
		return m.onBrowserShareStarted(x)
	case browserShareEnded:
		return m.onBrowserShareEnded(x), nil
	case sourceInboxReply:
		return m.onSourceInbox(x), nil
	case incomingPeerPolicyReply:
		return m.onIncomingPeerPolicy(x), nil
	case issuerReply:
		return m.onIssuer(x)
	case issuerExpired:
		return m.onIssuerExpired(x), nil
	case groupSendReply:
		return m.onGroupSend(x), nil
	case bookReply:
		return m.onBook(x), nil
	case incomingReviewReply:
		return m.onIncomingReview(x), nil
	case fileDismissReply:
		return m.onFileDismiss(x), nil
	case fileApprovalReply:
		return m.onFileApproval(x), nil
	case grantRevokeReply:
		return m.onGrantRevoke(x), nil
	case receiverGrantReply:
		return m.onReceiverGrant(x), nil
	case applyCreatePrepared:
		return m.onApplyCreatePrepared(x)
	case applyCreateExpired:
		return m.onApplyCreateExpired(x), nil
	case applyCreateFinished:
		return m.onApplyCreateFinished(x), nil
	case previewBatchPrepared:
		return m.onPreviewBatchPrepared(x)
	case previewBatchFinished:
		return m.onPreviewBatchFinished(x), nil
	case previewBatchExpired:
		return m.onPreviewBatchExpired(x), nil
	case syncDraftResult:
		return m.onSyncDraft(x), nil
	case retentionReply:
		return m.onHistoryRetention(x), nil
	case clipboardHistorySettingReply:
		return m.onHistorySetting(x), nil
	case historyDeleteLoaded:
		return m.onHistoryDeleteLoaded(x), nil
	case historyDeleteFinished:
		return m.onHistoryDeleteFinished(x), nil
	case clipboardHistoryCleared:
		if x.id == m.request && m.mode == clipboardHistoryClearing {
			m.mode, m.body, m.page = "", x.body, 0
		}
		return m, nil
	case syncPauseReply:
		return m.onSyncPause(x), nil
	case pairCardResult:
		return m.onPairCard(x), nil
	case composeReply:
		return m.onCompose(x), nil
	case clipboardPendingMessage:
		return m.onClipboardPending(x), nil
	case richReceiveResult:
		return m.onRichReceive(x), nil
	case archiveInboxReply:
		return m.onArchiveInbox(x), nil
	case discoveryReply:
		return m.onDiscovery(x), nil
	case networkProbeReply:
		return m.onNetworkProbe(x), nil
	case clipboardPullReply:
		return m.onClipboardPull(x), nil
	case clipboardFormatsReply:
		return m.onClipboardFormats(x), nil
	case clipboardPolicyReply:
		if m.mode == clipboardPolicyMode && m.request == x.id {
			if m.clipboardPolicy.resumeCancel != nil {
				m.clipboardPolicy.resumeCancel()
			}
			m.clipboardPolicy = clipboardPolicyViewState{status: x.status, notice: x.notice}
		}
		return m, nil
	case tea.WindowSizeMsg:
		if m.mode == archiveInboxMode && (m.width != x.Width || m.height != x.Height) {
			m.archiveInbox.offset = 0
		}
		if m.mode == networkProbeMode && (m.width != x.Width || m.height != x.Height) {
			m.networkProbe.offset = 0
		}
		if m.mode == browserShareMode && (m.width != x.Width || m.height != x.Height) {
			m.browserShare.offset = 0
		}
		if m.mode == sourceInboxMode && (m.width != x.Width || m.height != x.Height) {
			m.sourceInbox.offset = 0
		}
		if m.mode == clipboardPendingMode && (m.width != x.Width || m.height != x.Height) {
			m.clipboardPending.offset = 0
		}
		if m.mode == clipboardFormatsMode && (m.width != x.Width || m.height != x.Height) {
			m.clipboardFormats.offset = 0
		}
		if m.width != x.Width || m.height != x.Height {
			if m.mode == groupSendMode {
				m.groupSend.offset = 0
			}
			if m.mode == bookMode {
				m.peerBook.offset = 0
			}
		}
		if m.width != x.Width || m.height != x.Height {
			m.incomingReview.page = 0
			m.incomingReview.peer.page = 0
			m.trust.blockPage = 0
		}
		if d := m.syncDraft.applyCreate; d != nil && (m.width != x.Width || m.height != x.Height) {
			m.syncDraft.createPage = 0
		}
		if m.width != x.Width || m.height != x.Height {
			m.syncDraft.batch.page = 0
			if m.mode == fileApprovalMode {
				m.fileApproval.page = 0
			}
		}
		m.width, m.height = x.Width, x.Height
		if m.mode == "" && (m.title == "Overview" || m.title == shortcutsTitle) {
			m.page = min(max(0, m.page), m.menuMaxOffset())
		}
		if m.mode == "device" {
			m.page = min(max(0, m.page), m.selectedDeviceMaxOffset())
		}
		if m.mode == syncDraftMode && len(m.syncDraft.previewLines) > 0 {
			m.syncDraft.previewPage = 0
		}
		if m.title == networkTitle || m.title == syncReviewTitle || m.title == transferHistoryTitle || m.title == clipboardFileRequestsTitle {
			m.page = min(m.page, len(m.scrollLines())-1)
		}
		return m, nil
	case settingsReply:
		return m.applySettingsReply(x), nil
	case trustBlockedReply:
		return m.onBlockedTrustReply(x), nil
	case trustReply:
		if x.id == m.request && m.mode == "trust" {
			m.trust.peers = x.peers
			if x.err != nil {
				m.trust.err = x.err.Error()
			} else if len(x.peers) == 0 {
				m.trust.err = "No trusted peers."
			}
		}
		return m, nil
	case queueTick:
		if x.id == m.request && m.mode == "queue" {
			return m, m.selectionCommand(m.mode, x.id)
		}
		return m, nil
	case selection:
		if x.id == m.request {
			if m.mode == "queue" && x.mode == m.mode {
				if x.err == nil {
					selected := ""
					if m.page < len(m.choices) {
						selected = m.choices[m.page].Value
					}
					m.choices = x.choices
					m.page = min(m.page, max(0, len(m.choices)-1))
					for i, row := range m.choices {
						if row.Value == selected {
							m.page = i
							break
						}
					}
					m.body = ""
					if len(m.choices) == 0 {
						m.body = "No queued transfers."
					}
				} else {
					// Do not display stale progress or accept actions after a failed read.
					m.choices, m.page = nil, 0
					m.body = fmt.Sprintf("Queue unavailable: %q", x.err.Error())
				}
				return m, nextQueueTick(x.id)
			}
			m.choices = x.choices
			m.body = ""
			if x.err != nil {
				m.body = fmt.Sprintf("%q", x.err.Error())
			} else if len(m.choices) == 0 {
				m.body = "No available entries."
			}
		}
		return m, nil
	case reply:
		if x.id == m.request {
			m.title, m.body = x.title, x.body
		}
		return m, nil
	case tea.KeyMsg:
		if m.mode == inboxDismissMode || m.mode == inboxDismissWorking {
			return m.inboxDismissKey(x)
		}
		if m.mode == browserShareMode {
			return m.browserShareKey(x)
		}
		if m.mode == sourceInboxMode {
			return m.sourceInboxKey(x)
		}
		if m.mode == pairIssuerMode {
			return m.issuerKey(x)
		}
		if m.mode == clipboardFormatsMode {
			return m.clipboardFormatKey(x)
		}
		if m.mode == groupSendMode {
			return m.groupSendKey(x)
		}
		if m.mode == bookMode {
			return m.bookKey(x)
		}
		if m.mode == pairCardMode {
			return m.pairCardKey(x)
		}
		if m.mode == incomingReviewMode {
			return m.incomingReviewKey(x)
		}
		if m.mode == composeMode {
			return m.composeKey(x)
		}
		if m.mode == fileDismissMode {
			return m.fileDismissKey(x)
		}
		if m.mode == fileApprovalMode {
			return m.fileApprovalKey(x)
		}
		if m.mode == grantRevokeMode {
			return m.grantRevokeKey(x)
		}
		if m.mode == clipboardPendingMode {
			return m.clipboardPendingKey(x)
		}
		if m.mode == richReceiveMode {
			return m.richReceiveKey(x)
		}
		if m.mode == inboxForwardPeerMode || m.mode == inboxForwardReviewMode || m.mode == inboxForwardWorkingMode {
			return m.inboxForwardKey(x)
		}
		if m.mode == archiveInboxMode {
			return m.archiveInboxKey(x)
		}
		if m.mode == discoveryMode {
			return m.discoveryKey(x)
		}
		if m.mode == networkProbeMode {
			return m.networkProbeKey(x)
		}
		if m.mode == clipboardPullMode {
			return m.clipboardPullKey(x)
		}
		if m.mode == retentionMode {
			return m.historyRetentionKey(x)
		}
		if m.mode == clipboardHistorySettingMode {
			return m.historySettingKey(x)
		}
		if m.mode == syncGrantMode {
			return m.receiverGrantKey(x)
		}
		if m.mode == syncDraftMode {
			return m.syncDraftKey(x)
		}
		if m.mode == historyDeleteMode {
			return m.historyDeleteKey(x)
		}
		if m.mode == clipboardHistoryConfirm || m.mode == clipboardHistoryClearing {
			return m.clipboardHistoryClearKey(x)
		}
		if m.mode == syncPauseMode {
			return m.syncPauseKey(x)
		}
		if m.mode == clipboardPolicyMode {
			return m.clipboardPolicyKey(x)
		}
		if m.mode == queueConfirmMode {
			return m.queueConfirmKey(x)
		}
		if m.mode == settingsMode {
			return m.settingsKey(x)
		}
		if m.mode == "trust" {
			return m.trustKey(x)
		}
		if m.mode == "inbox save" {
			return m.inboxSaveKey(x)
		}
		if m.mode == "device" {
			switch x.String() {
			case "j", "down":
				m.page = min(m.page+1, m.selectedDeviceMaxOffset())
				return m, nil
			case "k", "up":
				m.page = max(0, m.page-1)
				return m, nil
			case "ctrl+c":
				return m, tea.Quit
			case "esc", "x", "p":
				m.target = choice{}
				return m.selectFrom("devices")
			case "M":
				if !x.Paste && !x.Alt {
					return m.openCompose()
				}
			case "f":
				var err error
				m.dir, err = os.Getwd()
				if err != nil {
					m.body = fmt.Sprintf("%q", err.Error())
					return m, nil
				}
				return m.selectFrom("files")
			case "i":
				m.target = choice{}
				return m.selectFrom("inbox")
			case "I":
				m.target = choice{}
				return m.load("inbox")
			case "T":
				m.target = choice{}
				return m.beginTrust(trustList)
			}
			return m, nil
		}
		if m.mode == "inbox" {
			switch x.String() {
			case "T":
				return m.beginTrust(trustList)
			case "I":
				return m.load("inbox")
			}
		}
		if m.mode != "" {
			if m.mode == "devices" {
				if !m.deviceSearch && !x.Paste && !x.Alt {
					switch x.String() {
					case "P":
						return m.beginTrust(trustName)
					case "r":
						return m.selectFrom("devices")
					}
				}
				if x.String() == "B" && !m.deviceSearch && !x.Paste && !x.Alt {
					return m.openDiscovery()
				}
				if x.String() == "/" && !m.deviceSearch {
					m.deviceSearch = true
					return m, nil
				}
				if m.deviceSearch && x.String() != "ctrl+c" {
					return m.searchDeviceKey(x), nil
				}
				if x.String() == "esc" && m.deviceQuery != "" {
					m.deviceQuery, m.page = "", 0
					return m, nil
				}
			}
			choices := m.visibleChoices()
			switch x.String() {
			case "ctrl+c":
				return m, tea.Quit
			case "esc", "x":
				if m.mode == "files" && m.target.Value != "" {
					m.mode = "device"
					m.title = "Selected device"
					m.body = ""
					m.page = 0
					return m, nil
				}
				m.target = choice{}
				m.request++
				m.mode = ""
				m.choices = nil
				m.page = 0
				m.title = "Overview"
				m.body = "Choose a view."
				return m, nil
			case "j", "down":
				if m.page+1 < len(choices) {
					m.page++
				}
				return m, nil
			case "k", "up":
				if m.page > 0 {
					m.page--
				}
				return m, nil
			}
			if len(choices) > m.page {
				selected := choices[m.page]
				if m.mode == "inbox" && !x.Paste && !x.Alt && selected.Receipt != nil {
					switch x.String() {
					case "f":
						return m.beginInboxForward(selected)
					case "d":
						return m.beginInboxDismiss(selected)
					}
				}
				if m.mode == "queue actions" {
					if x.String() == "e" && !x.Paste && !x.Alt && (selected.QueueStatus == "queued" || selected.QueueStatus == "paused") {
						return m.confirmQueue("expire", selected), nil
					}
					if x.Paste || x.Alt {
						return m, nil
					}
					actions := map[string]string{"c": "cancel", "r": "retry", "a": "prioritize", "p": "pause", "u": "resume", "d": "discard"}
					if act := actions[x.String()]; act != "" {
						if act == "cancel" || act == "discard" {
							return m.confirmQueue(act, selected), nil
						}
						return m.submit("queue", map[string]string{"id": selected.Value, "action": act})
					}
				}
				if x.String() == "s" && m.mode == "files" && selected.Dir && selected.Label != "../" {
					m.path = selected.Value
					return m.chooseDestination()
				}
				if x.String() == "enter" {
					if m.mode == "inbox" && selected.Receipt != nil {
						m.mode = "inbox save"
						m.title, m.body = "Save inbox copy", ""
						m.inboxTarget, m.inboxDestination = selected, ""
						return m, nil
					}
					if m.mode == "devices" {
						m.mode = "device"
						m.title = "Selected device"
						m.target = selected
						m.body = ""
						m.page = 0
						m.choices = nil
						return m, nil
					}
					if m.mode == "files" {
						if selected.Dir {
							m.dir = selected.Value
							return m.selectFrom("files")
						}
						m.path = selected.Value
						return m.chooseDestination()
					}
					if m.mode == "choose peer" {
						return m.sendTo(selected)
					}
				}
			}
			return m, nil
		}
		if !x.Paste && !x.Alt && x.String() == "?" && m.body != "Submitting…" {
			m.request++ // Discard replies from the abandoned view.
			m.title, m.body, m.page = shortcutsTitle, "", 0
			return m, nil
		}
		if m.title == "Overview" || m.title == shortcutsTitle {
			switch x.String() {
			case "j", "down":
				m.page = min(m.page+1, m.menuMaxOffset())
				return m, nil
			case "k", "up":
				m.page = max(0, m.page-1)
				return m, nil
			case "esc":
				if m.title == shortcutsTitle {
					m.title, m.body, m.page = "Overview", "Choose a view.", 0
					return m, nil
				}
			}
		}
		switch x.String() {
		case "B":
			if !x.Paste && !x.Alt {
				return m.openDiscovery()
			}
		case "X":
			if !x.Paste && !x.Alt {
				return m.openBrowserShare()
			}
		case "E":
			if !x.Paste && !x.Alt {
				return m.openSourceInbox()
			}
		case "Y":
			if !x.Paste && !x.Alt {
				return m.openIssuer()
			}
		case "Z":
			if !x.Paste && !x.Alt {
				return m.openArchiveInbox()
			}
		case "V":
			if !x.Paste && !x.Alt {
				return m.openAdHocSend()
			}
		case "G":
			if !x.Paste && !x.Alt {
				return m.openBook()
			}
		case "M":
			if !x.Paste && !x.Alt {
				m.target = choice{}
				return m.openCompose()
			}
		case "K":
			if !x.Paste && !x.Alt {
				return m.openPairCard()
			}
		case "P":
			if !x.Paste && !x.Alt {
				return m.beginTrust(trustName)
			}
		case "T":
			return m.beginTrust(trustList)
		case "f":
			m.target = choice{}
			var e error
			m.dir, e = os.Getwd()
			if e != nil {
				m.body = fmt.Sprintf("%q", e.Error())
				return m, nil
			}
			return m.selectFrom("files")
		case "Q":
			return m.selectFrom("queue actions")
		case "g":
			return m.loadSyncReview()
		case "r":
			if m.title == syncReviewTitle && !x.Paste {
				m, cmd := m.openSyncDraft()
				m.syncDraft.receiptLookup = true
				return m, cmd
			}
		case "R":
			if m.title == syncReviewTitle {
				return m.openGrantRevoke()
			}
		case "a":
			if m.title == clipboardFileRequestsTitle {
				return m.openFileApproval()
			}
			if m.title == syncReviewTitle {
				return m.openReceiverGrant()
			}
		case "A":
			if m.title == syncReviewTitle && !x.Paste && reviewedCreateAvailable() {
				return m.openApplyCreateDraft()
			}
		case "D":
			if m.title == clipboardFileRequestsTitle && !x.Paste {
				return m.openFileDismiss()
			}
			if m.title == clipboardHistoryTitle && !x.Paste {
				return m.openHistoryDelete()
			}
			if m.title == syncReviewTitle && !x.Paste {
				return m.openOneCreateDraft()
			}
		case "d":
			if m.title == syncReviewTitle {
				return m.openSyncDraft()
			}
		case "w":
			if m.title == syncReviewTitle {
				return m.openSyncPause()
			}
		case "W":
			if m.title == syncReviewTitle {
				return m.openPausedWatchDraft()
			}
		case "esc":
			if m.title == networkTitle || m.title == syncReviewTitle || m.title == clipboardHistoryTitle || m.title == transferHistoryTitle || m.title == clipboardFileRequestsTitle {
				m.request++
				m.title, m.body, m.page = "Overview", "Choose a view.", 0
				return m, nil
			}
			return m, tea.Quit
		case "x", "ctrl+c":
			return m, tea.Quit
		case "p":
			m.target = choice{}
			return m.selectFrom("devices")
		case "i":
			return m.selectFrom("inbox")
		case "I":
			return m.load("inbox")
		case "q":
			return m.selectFrom("queue")
		case "s":
			return m.load("status")
		case "N":
			if !x.Paste && !x.Alt {
				return m.openIncomingReview()
			}
		case "v":
			if m.title == networkTitle && !x.Paste && !x.Alt {
				return m.openNetworkProbe()
			}
		case "n":
			return m.loadNetworks()
		case "S":
			return m.openSettings()
		case "c":
			if m.title == clipboardHistoryTitle && !x.Paste {
				m.mode = clipboardHistoryConfirm
				return m, nil
			}
		case "e":
			if m.title == clipboardHistoryTitle && !x.Paste {
				return m.openHistoryRetention()
			}
		case "o":
			if m.title == clipboardHistoryTitle {
				return m.openHistorySetting()
			}
		case "H":
			return m.loadClipboardHistory()
		case "C":
			return m.loadClipboardPolicy(false)
		case "F":
			return m.loadClipboardFileRequests()
		case "U":
			if !x.Paste && !x.Alt {
				return m.openRichReceive()
			}
		case "L":
			if !x.Paste && !x.Alt {
				return m.openClipboardPull()
			}
		case "O":
			if !x.Paste {
				return m.openClipboardPending()
			}
		case "J":
			return m.loadTransferHistory()
		case "down", "j":
			if m.page+1 < len(m.scrollLines()) {
				m.page++
			}
		case "up", "k":
			if m.page > 0 {
				m.page--
			}
		}
	}
	return m, nil
}
func (m screen) chooseDestination() (screen, tea.Cmd) {
	if m.target.Value != "" {
		return m.sendTo(m.target)
	}
	return m.selectFrom("choose peer")
}

func (m screen) sendTo(peer choice) (screen, tea.Cmd) {
	if peer.Pin == "" {
		m.body = "No saved identity. Refresh the device list."
		return m, nil
	}
	m.target = choice{}
	return m.submit("send", map[string]any{"peer": peer.Value, "target_fingerprint": peer.Pin, "paths": []string{m.path}, "kind": "file"})
}

func (m screen) accent(s string) string {
	if !m.color {
		return s
	}
	return "\x1b[1;34m" + s + "\x1b[0m"
}

func (m screen) fit(s string) string {
	width := m.width
	if width <= 0 {
		width = 80
	}
	// Non-ASCII display cells may be two columns wide; use a conservative bound.
	cells := 0
	for i, r := range s {
		n := 1
		if r > 127 {
			n = 2
		}
		if cells+n > width {
			return s[:i]
		}
		cells += n
	}
	return s
}

func (m screen) View() string {
	if m.mode == inboxDismissMode || m.mode == inboxDismissWorking {
		return m.inboxDismissView()
	}
	if m.mode == browserShareMode {
		return m.browserShareView()
	}
	if m.mode == sourceInboxMode {
		return m.sourceInboxView()
	}
	if m.mode == pairIssuerMode {
		return m.issuerView()
	}
	if m.mode == clipboardFormatsMode {
		return m.clipboardFormatView()
	}
	if m.mode == groupSendMode {
		return m.groupSendView()
	}
	if m.mode == bookMode {
		return m.bookView()
	}
	if m.mode == pairCardMode {
		return m.pairCardView()
	}
	if m.mode == incomingReviewMode {
		return m.incomingReviewView()
	}
	if m.mode == composeMode {
		return m.composeView()
	}
	if m.mode == fileDismissMode {
		return m.fileDismissView()
	}
	if m.mode == fileApprovalMode {
		return m.fileApprovalView()
	}
	if m.mode == grantRevokeMode {
		return m.grantRevokeView()
	}
	if m.mode == clipboardPendingMode {
		return m.clipboardPendingView()
	}
	if m.mode == richReceiveMode {
		return m.richReceiveView()
	}
	if m.mode == inboxForwardPeerMode || m.mode == inboxForwardReviewMode || m.mode == inboxForwardWorkingMode {
		return m.inboxForwardView()
	}
	if m.mode == archiveInboxMode {
		return m.archiveInboxView()
	}
	if m.mode == discoveryMode {
		return m.discoveryView()
	}
	if m.mode == networkProbeMode {
		return m.networkProbeView()
	}
	if m.mode == clipboardPullMode {
		return m.clipboardPullView()
	}
	if m.mode == retentionMode {
		return m.historyRetentionView()
	}
	if m.mode == clipboardHistorySettingMode {
		return m.historySettingView()
	}
	if m.mode == syncGrantMode {
		return m.receiverGrantView()
	}
	if m.mode == syncDraftMode {
		return m.syncDraftView()
	}
	if m.mode == historyDeleteMode {
		return m.historyDeleteView()
	}
	if m.mode == clipboardHistoryConfirm || m.mode == clipboardHistoryClearing {
		return m.clipboardHistoryClearView()
	}
	if m.mode == syncPauseMode {
		return m.syncPauseView()
	}
	if m.mode == clipboardPolicyMode {
		return m.clipboardPolicyView()
	}
	if m.mode == queueConfirmMode {
		return m.queueConfirmView()
	}
	if m.mode == settingsMode {
		return m.settingsView()
	}
	if m.mode == "trust" {
		return m.trustView()
	}
	if m.mode == "" && (m.title == "Overview" || m.title == shortcutsTitle) {
		return m.menuView()
	}
	if m.mode == "devices" || m.mode == "choose peer" {
		return m.devicePickerView()
	}
	var w strings.Builder
	line := func(s string) { fmt.Fprintln(&w, m.fit(s)) }
	fmt.Fprintln(&w, m.accent(m.fit(productDisplayName+"  /  "+m.title)))
	if m.mode == "device" {
		return m.selectedDeviceView()
	}
	if m.mode == "inbox save" {
		line(fmt.Sprintf("Item: %q", m.inboxTarget.Label))
		line("Destination file (new name only):")
		line(fmt.Sprintf("> %q", m.inboxDestination))
		line("enter Save copy  ctrl+u Clear  esc Back")
		return w.String()
	}
	if m.mode != "" {
		if m.mode == "files" {
			line(fmt.Sprintf("%q", m.dir))
			if m.target.Value != "" {
				line("To: " + fmt.Sprintf("%q", m.target.Label))
			}
		}
		if m.body != "" {
			for _, row := range m.wrapMenuText(m.body) {
				line(row)
			}
		}
		choices := m.visibleChoices()
		rows := 14
		if m.height > 0 && m.height-7 < rows {
			rows = max(1, m.height-7)
		}
		if queueMode(m.mode) && m.height > 0 {
			rows = min(rows, max(1, m.height-9))
		}
		base := m.page / rows * rows
		for i := base; i < len(choices) && i < base+rows; i++ {
			label := fmt.Sprintf("%q", choices[i].Label)
			if i == m.page {
				fmt.Fprintln(&w, m.accent(m.ellipsize("> "+label)))
			} else {
				line(m.ellipsize("  " + label))
			}
		}
		if queueMode(m.mode) && m.page < len(m.choices) {
			for _, detail := range progressLines(m.choices[m.page].Progress) {
				line(detail)
			}
		}
		switch m.mode {
		case "queue actions":
			line("c cancel  p pause  u resume")
			line("r retry  a prioritize  d discard")
			line("e Set waiting transfer expiry")
		case "files":
			line("enter open / send  s send folder")
		case "inbox":
			line("enter Save a verified copy  I Details")
			line("d Review dismissal  f Forward verified item")
		}
		line("j/k navigate  esc back")
		return w.String()
	}
	lines := m.scrollLines()
	start := min(m.page, max(0, len(lines)-1))
	end := min(len(lines), start+18)
	if m.height > 0 {
		end = min(end, start+max(1, m.height-7))
	}
	for _, s := range lines[start:end] {
		line(s)
	}
	line("")
	if m.title == clipboardFileRequestsTitle {
		line("a Review approval")
		line("D Review dismissal")
		line("F Refresh  j/k Scroll  esc Back")
		return w.String()
	}
	if m.title == transferHistoryTitle {
		line("J Refresh  j/k Scroll  esc Back")
		return w.String()
	}
	if m.title == clipboardHistoryTitle {
		line("o Change history setting")
		line("e Edit history retention")
		line("D Delete one stored entry")
		line("c Clear stored history")
		line("H Refresh  j/k Scroll  esc Back")
		return w.String()
	}
	if m.title == syncReviewTitle {
		line("D Check one new file")
		line("r Check create result")
		if reviewedCreateAvailable() {
			line("A Review and create one file")
		}
		line("w Manage watches  d Preview sync")
		line("a Create receiving grant")
		line("R Revoke receiving grant")
		line("W New paused watch")
		line("g Refresh")
		line("j/k Scroll")
		line("esc Back  x Quit")
		return w.String()
	}
	if m.title == networkTitle {
		line("n Refresh  v Review paired probe")
		line("j/k Scroll")
		line("esc Back  x Quit")
		return w.String()
	}
	for _, hint := range m.wrapMenuText("p Devices  f Send  i Inbox  q Queue") {
		line(hint)
	}
	for _, hint := range m.wrapMenuText("? All shortcuts  j/k Scroll  x Quit") {
		line(hint)
	}
	return w.String()
}
func Terminal(ctx context.Context, state string, in *os.File, out io.Writer) error {
	fi, e := in.Stat()
	if e != nil || fi.Mode()&os.ModeCharDevice == 0 || os.Getenv("TERM") == "" || os.Getenv("TERM") == "dumb" {
		return Run(ctx, state, in, out)
	}
	p := tea.NewProgram(withTerminal(newHomeModel(ctx, state, os.Getenv("NO_COLOR") == ""), out), tea.WithInput(in), tea.WithOutput(out), tea.WithContext(ctx), tea.WithAltScreen())
	_, e = p.Run()
	return e
}

// withTerminal lets the home screen write into the terminal's clipboard.
func withTerminal(m homeModel, out io.Writer) homeModel {
	m.termOut = out
	return m
}
