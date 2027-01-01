package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	homePollTimeout    = 14 * time.Second
	homeRetryDelay     = 2 * time.Second
	homeConfirmGuard   = 500 * time.Millisecond
	homeSentDisplayTTL = 4 * time.Second
	homePairDoneTTL    = 1600 * time.Millisecond
	homeDownHint       = "Start MeDrop with: share daemon start"
)

type homeView struct {
	Revision   string             `json:"revision"`
	Self       homeSelf           `json:"self"`
	Listening  homeListening      `json:"listening"`
	Visibility string             `json:"visibility,omitempty"`
	Remote     client.RemoteState `json:"remote"`
	Guest      *client.GuestPage  `json:"guest,omitempty"`
	People     []homePeer         `json:"people"`
	Nearby     []homeNearby       `json:"nearby"`
	Tailnet    []homeTailnet      `json:"tailnet"`
	Pairing    *homePairing       `json:"pairing,omitempty"`
	Incoming   []homeIncoming     `json:"incoming"`
	SyncAsks   []homeSyncAsk      `json:"sync_asks"`
	Sending    []homeSend         `json:"sending"`
	Received   []homeReceived     `json:"received"`
	Folder     string             `json:"folder"`
}

type homeSelf struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Address     string `json:"address"`
	Setup       bool   `json:"setup,omitempty"`
}

type homeListening struct {
	Asked     bool `json:"asked"`
	On        bool `json:"on"`
	Reachable bool `json:"reachable"`
	Fixed     bool `json:"fixed,omitempty"`
}

type homePeer struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Device      string `json:"device,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Mine        bool   `json:"mine"`
	Presence    string `json:"presence"`
	Via         string `json:"via,omitempty"`
}

type homeNearby struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Device  string `json:"device,omitempty"`
	OS      string `json:"os,omitempty"`
	App     string `json:"app,omitempty"`
	ID      string `json:"id,omitempty"`
}

type homePairing struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Device   string `json:"device,omitempty"`
	Code     string `json:"code,omitempty"`
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	Incoming bool   `json:"incoming"`
	Known    bool   `json:"known,omitempty"`
}

type homeTailnet struct {
	Name   string `json:"name"`
	Device string `json:"device"`
	OS     string `json:"os,omitempty"`
	Online bool   `json:"online"`
}

type homeSyncAsk struct {
	ID          string `json:"id"`
	Peer        string `json:"peer"`
	Label       string `json:"label"`
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name"`
}

type homeIncoming struct {
	ID          string `json:"id"`
	Peer        string `json:"peer"`
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Size        int64  `json:"size"`
	Files       int    `json:"files,omitempty"`
	Bytes       int64  `json:"bytes,omitempty"`
}

type homeSend struct {
	ID          string `json:"id"`
	Peer        string `json:"peer"`
	Fingerprint string `json:"fingerprint"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Files       int    `json:"files"`
	Bytes       int64  `json:"bytes"`
	Sent        int64  `json:"sent"`
	State       string `json:"state"`
	Error       string `json:"error,omitempty"`
	Skipped     int    `json:"skipped,omitempty"`
}

type homeReceived struct {
	TransferKey string `json:"transfer_key"`
	Digest      string `json:"digest"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Kind        string `json:"kind"`
	Size        int64  `json:"size"`
	Sender      string `json:"sender"`
	Received    string `json:"received"`
}

type homeRowKind int

const (
	rowHeading homeRowKind = iota
	rowPerson
	rowNearby
	rowReceived
	rowTailnet
)

type homeRow struct {
	kind        homeRowKind
	heading     string
	key         string
	peer        homePeer
	nearby      homeNearby
	tailnet     homeTailnet
	received    homeReceived
	items       []homeReceived
	extraFiles  int
	totalSize   int64
	displayName string
}

type homePrompt int

const (
	promptNone homePrompt = iota
	promptSendMenu
	promptFiles
	promptText
	promptReceived
	promptRename
	promptFolder
	promptInstall
	promptSettings
	promptGuest
)

type homeStatus struct {
	note        string
	bad         bool
	hasProgress bool
	progress    float64
}

type homePollMsg struct {
	seq  int
	view homeView
	err  error
}

type homeRetryMsg struct {
	seq int
}

type homeActionMsg struct {
	kind     string
	id       string
	on       bool
	mode     string
	nearbyID string
	jobID    string
	err      error
}

type homeClearSentMsg struct {
	id string
}

type homePairAutoCloseMsg struct {
	id string
}

type homeModel struct {
	ctx             context.Context
	state           string
	color           bool
	lightBG         bool
	now             func() time.Time
	width           int
	height          int
	view            homeView
	hasView         bool
	since           string
	pollSeq         int
	polling         bool
	down            bool
	pollErr         string
	actionErr       string
	rows            []homeRow
	cursor          int
	selectedKey     string
	scroll          int
	prompt          homePrompt
	targetPeer      homePeer
	targetNearby    homeNearby
	targetLocalSend bool
	localSendJobs   map[string]string
	targetReceived  homeReceived
	receivedCount   int
	receivedSize    int64
	input           string
	completions     []string
	firstRunBusy    bool
	setupStep       int  // first-run questions: name, then kind
	setupDone       bool // answered or skipped this time
	setupName       string
	termOut         io.Writer // the terminal, for copying into its clipboard; nil in tests
	pairID          string
	pairState       string
	pairReadyAt     time.Time
	pairBusy        bool
	dismissedPairID string
	incomingID      string
	incomingReadyAt time.Time
	incomingBusyID  string
	sendBusy        bool
	sentUntil       map[string]time.Time
	sentHidden      map[string]bool
	renameSelf      bool
	renameFrom      string
	labelBusy       bool
	targetAsk       homeSyncAsk
	targetTailnet   homeTailnet
	syncAskID       string
	syncAskReadyAt  time.Time
	syncAskBusyID   string
	settingsSeq     int
	hsettings       homeSettingsState
	guestSeq        int
	guestBusy       bool
	guestErr        string
	guestInvert     bool
	undo            []homeUndo
	undoSeq         int
	advanced        *screen
}

func newHomeModel(ctx context.Context, state string, color bool) homeModel {
	return homeModel{
		ctx:     ctx,
		state:   state,
		color:   color,
		lightBG: isLightTerminal(),
		now:     time.Now,
		width:   80,
		height:  24,
		cursor:  -1,
	}
}

func (m homeModel) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m homeModel) displayWidth() int {
	if m.width <= 0 {
		return 80
	}
	return m.width
}

func (m homeModel) displayHeight() int {
	if m.height <= 0 {
		return 24
	}
	return m.height
}

func (m homeModel) accent(s string) string {
	return (screen{color: m.color}).accent(s)
}

func (m homeModel) Init() tea.Cmd {
	// Init has a value receiver in Bubble Tea, so use the current pollSeq (0)
	// rather than incrementing a copy that will be discarded.
	if m.termOut == nil {
		return m.fetchHome(m.pollSeq, "")
	}
	return tea.Batch(m.fetchHome(m.pollSeq, ""), m.waitSharedCopy(-1))
}

func (m homeModel) startPoll(since string) (homeModel, tea.Cmd) {
	m.pollSeq++
	m.polling = true
	return m, m.fetchHome(m.pollSeq, since)
}

func (m homeModel) fetchHome(seq int, since string) tea.Cmd {
	ctx := m.ctx
	state := m.state
	route := "home"
	if since != "" {
		route = "home?since=" + url.QueryEscape(since)
	}
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, homePollTimeout)
		defer cancel()
		raw, err := client.Call(c, state, "GET", route, nil)
		if err != nil {
			return homePollMsg{seq: seq, err: err}
		}
		var view homeView
		if err := json.Unmarshal(raw, &view); err != nil {
			return homePollMsg{seq: seq, err: err}
		}
		return homePollMsg{seq: seq, view: view}
	}
}

func (m homeModel) postAction(kind, id, route string, payload any, on bool) tea.Cmd {
	ctx := m.ctx
	state := m.state
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, err := client.Call(c, state, "POST", route, payload)
		return homeActionMsg{kind: kind, id: id, on: on, err: err}
	}
}

func (m homeModel) postVisibility(kind, mode string) tea.Cmd {
	ctx := m.ctx
	state := m.state
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		got, err := client.SetVisibility(c, state, mode)
		return homeActionMsg{kind: kind, mode: got, on: got != client.VisibilityOff, err: err}
	}
}

func (m homeModel) postLocalSend(nearbyID string, paths []string, text string) tea.Cmd {
	ctx := m.ctx
	state := m.state
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		jobID, err := client.SendLocalSend(c, state, nearbyID, paths, text)
		return homeActionMsg{kind: "localsend-send", nearbyID: nearbyID, jobID: jobID, err: err}
	}
}

func (m homeModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch x := msg.(type) {
	case sharedCopyMsg:
		return m.onSharedCopy(x)

	case sharedRetryMsg:
		return m, m.waitSharedCopy(-1)

	case homePollMsg:
		if x.seq != m.pollSeq {
			return m, nil
		}
		m.polling = false
		if x.err != nil {
			m.down = true
			m.pollErr = homeDownHint
			m.since = ""
			m.pollSeq++
			retrySeq := m.pollSeq
			return m, tea.Tick(homeRetryDelay, func(time.Time) tea.Msg {
				return homeRetryMsg{seq: retrySeq}
			})
		}
		m.down = false
		m.pollErr = ""
		m.hasView = true
		cmd := m.applyView(x.view)
		var pollCmd tea.Cmd
		m, pollCmd = m.startPoll(m.since)
		return m, tea.Batch(cmd, pollCmd)

	case homeRetryMsg:
		if x.seq != m.pollSeq || m.polling {
			return m, nil
		}
		return m.startPoll("")

	case homeUndoMsg:
		m.undo = slices.DeleteFunc(m.undo, func(u homeUndo) bool { return u.seq == x.seq })
		return m, nil

	case homeClearSentMsg:
		if m.sentHidden == nil {
			m.sentHidden = make(map[string]bool)
		}
		m.sentHidden[x.id] = true
		delete(m.sentUntil, x.id)
		return m, nil

	case homePairAutoCloseMsg:
		if p := m.activePairing(); p != nil && p.ID == x.id && p.State == "done" {
			m.dismissedPairID = x.id
			return m, m.postAction("pair-cancel", x.id, "pair/nearby/cancel", map[string]string{"id": x.id}, false)
		}
		return m, nil

	case homeActionMsg:
		return m.onAction(x)

	case homeSettingsReply:
		return m.onHomeSettingsReply(x), nil

	case guestReply:
		return m.onGuestReply(x), nil

	case tea.WindowSizeMsg:
		m.width = x.Width
		m.height = x.Height
		m.keepCursorVisible()
		if m.advanced != nil {
			updated, cmd := m.advanced.Update(x)
			next := updated.(screen)
			m.advanced = &next
			return m, cmd
		}
		return m, nil
	}

	if m.advanced != nil {
		return m.updateAdvanced(msg)
	}

	if k, ok := msg.(tea.KeyMsg); ok {
		return m.handleKey(k)
	}
	return m, nil
}

func (m homeModel) onAction(x homeActionMsg) (homeModel, tea.Cmd) {
	switch x.kind {
	case "first-run":
		m.firstRunBusy = false
		if x.err == nil {
			m.view.Listening.Asked = true
			if x.mode != "" {
				m.view.Visibility = x.mode
				m.view.Listening.On = x.mode != client.VisibilityOff
			} else {
				m.view.Listening.On = x.on
			}
			m.actionErr = ""
		} else {
			m.actionErr = friendlyFeatureError(x.err)
		}

	case "visibility":
		if x.err == nil {
			m.view.Visibility = x.mode
			m.view.Listening.On = x.mode != client.VisibilityOff
			m.actionErr = ""
		} else {
			m.actionErr = friendlyFeatureError(x.err)
		}

	case "toggle-receiving":
		if x.err == nil {
			m.view.Listening.On = x.on
			if x.on {
				m.view.Visibility = client.VisibilityEveryone
			} else {
				m.view.Visibility = client.VisibilityOff
			}
			m.actionErr = ""
		} else {
			m.actionErr = friendlyFeatureError(x.err)
		}

	case "localsend-send":
		m.sendBusy = false
		if x.err != nil {
			m.actionErr = friendlyFeatureError(x.err)
		} else {
			if m.localSendJobs == nil {
				m.localSendJobs = make(map[string]string)
			}
			m.localSendJobs[x.nearbyID] = x.jobID
			m.actionErr = ""
			m.closePrompt()
		}

	case "pair-start":
		m.pairBusy = false
		if x.err != nil {
			m.actionErr = homeErrorText(x.err)
		} else {
			m.actionErr = ""
		}

	case "pair-confirm":
		m.pairBusy = false
		if x.err != nil {
			m.actionErr = homeErrorText(x.err)
		} else {
			m.actionErr = ""
		}

	case "pair-cancel":
		m.pairBusy = false
		if x.err != nil {
			m.actionErr = homeErrorText(x.err)
			if m.view.Pairing != nil && m.view.Pairing.ID == x.id && isTerminalPairing(m.view.Pairing.State) {
				m.dismissedPairID = x.id
			}
		} else {
			m.actionErr = ""
			m.dismissedPairID = x.id
		}

	case "incoming":
		if m.incomingBusyID == x.id {
			m.incomingBusyID = ""
		}
		if x.err != nil {
			m.actionErr = homeErrorText(x.err)
		} else {
			m.actionErr = ""
			m.view.Incoming = slices.DeleteFunc(m.view.Incoming, func(n homeIncoming) bool {
				return n.ID == x.id
			})
			m.syncIncomingGuard()
		}

	case "send":
		m.sendBusy = false
		if x.err != nil {
			m.actionErr = homeErrorText(x.err)
		} else {
			m.actionErr = ""
			m.closePrompt()
		}

	case "label", "self-name":
		m.labelBusy = false
		if x.err != nil {
			m.actionErr = homeErrorText(x.err)
		} else {
			m.actionErr = ""
			if m.prompt == promptRename {
				m.closePrompt()
			}
		}

	case "sync-answer":
		if m.syncAskBusyID == x.id {
			m.syncAskBusyID = ""
		}
		if x.err != nil {
			m.actionErr = homeErrorText(x.err)
		} else {
			m.actionErr = ""
			m.view.SyncAsks = slices.DeleteFunc(m.view.SyncAsks, func(a homeSyncAsk) bool {
				return a.ID == x.id
			})
			m.syncAskGuard()
			if m.prompt == promptFolder {
				m.closePrompt()
			}
		}

	case "dismiss", "clear", "restore":
		if x.err != nil {
			m.actionErr = homeErrorText(x.err)
		} else {
			m.actionErr = ""
		}
	}
	m.keepCursorVisible()
	return m, nil
}

func (m *homeModel) applyView(v homeView) tea.Cmd {
	now := m.clock()
	m.view = v
	m.since = v.Revision
	if v.Pairing == nil || v.Pairing.ID != m.dismissedPairID {
		m.dismissedPairID = ""
	}
	if m.sentUntil == nil {
		m.sentUntil = make(map[string]time.Time)
	}
	if m.sentHidden == nil {
		m.sentHidden = make(map[string]bool)
	}
	var cmds []tea.Cmd
	for _, s := range v.Sending {
		if s.State != "done" || m.sentHidden[s.ID] {
			continue
		}
		if _, seen := m.sentUntil[s.ID]; !seen {
			id := s.ID
			m.sentUntil[id] = now.Add(homeSentDisplayTTL)
			cmds = append(cmds, tea.Tick(homeSentDisplayTTL, func(time.Time) tea.Msg {
				return homeClearSentMsg{id: id}
			}))
		}
	}
	if cmd := m.syncPairGuard(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	m.syncIncomingGuard()
	m.syncAskGuard()
	m.rebuildRows()
	return tea.Batch(cmds...)
}

func (m *homeModel) syncPairGuard() tea.Cmd {
	p := m.activePairing()
	if p == nil {
		m.pairID = ""
		m.pairState = ""
		m.pairReadyAt = time.Time{}
		return nil
	}
	changed := p.ID != m.pairID || p.State != m.pairState
	m.pairID = p.ID
	m.pairState = p.State
	if changed && p.State == "compare" {
		m.pairReadyAt = m.clock().Add(homeConfirmGuard)
	}
	if changed && p.State == "done" {
		id := p.ID
		return tea.Tick(homePairDoneTTL, func(time.Time) tea.Msg {
			return homePairAutoCloseMsg{id: id}
		})
	}
	return nil
}

func (m *homeModel) syncIncomingGuard() {
	if len(m.view.Incoming) == 0 {
		m.incomingID = ""
		m.incomingReadyAt = time.Time{}
		return
	}
	id := m.view.Incoming[0].ID
	if id != m.incomingID {
		m.incomingID = id
		m.incomingReadyAt = m.clock().Add(homeConfirmGuard)
		m.incomingBusyID = ""
	}
}

func (m homeModel) activePairing() *homePairing {
	if m.view.Pairing == nil || m.view.Pairing.ID == m.dismissedPairID {
		return nil
	}
	return m.view.Pairing
}

func (m homeModel) showingFirstRun() bool {
	return m.hasView && !m.view.Listening.Asked && !m.view.Listening.Fixed
}

func (m homeModel) showingPairing() bool {
	return m.hasView && m.activePairing() != nil && !m.typing()
}

func (m homeModel) showingIncoming() bool {
	return m.hasView && len(m.view.Incoming) > 0 && !m.showingPairing() && !m.typing()
}

// typing holds questions back, or the next letter of a message could answer one.
func (m homeModel) typing() bool {
	return m.prompt == promptText || m.prompt == promptFiles || m.prompt == promptRename || m.prompt == promptFolder || m.prompt == promptGuest || m.prompt == promptSettings
}

func (m homeModel) showingOffLine() bool {
	return m.hasView && !m.view.Listening.Fixed && m.effectiveVisibility() == client.VisibilityOff
}

func (m homeModel) targetDisplayName() string {
	if m.targetLocalSend {
		return cleanText(m.targetNearby.Name)
	}
	return personLabel(m.targetPeer)
}

func (m homeModel) asked() bool {
	return m.hasView && (m.activePairing() != nil || len(m.view.Incoming) > 0 || m.waitingSyncAsks() > 0)
}

// guardKeys starts the wait again when a held back question comes into view.
func (m *homeModel) guardKeys() {
	ready := m.clock().Add(homeConfirmGuard)
	m.pairReadyAt, m.incomingReadyAt, m.syncAskReadyAt = ready, ready, ready
}

var receivedSuffixRe = regexp.MustCompile(`-\d+$`)

func (m *homeModel) rebuildRows() {
	prevKey := m.selectedKey
	prevCursor := m.cursor
	rows := make([]homeRow, 0, len(m.view.People)+len(m.view.Nearby)+len(m.view.Received)+4)

	var mine, people []homePeer
	for _, p := range m.view.People {
		if p.Mine {
			mine = append(mine, p)
		} else {
			people = append(people, p)
		}
	}
	if len(mine) > 0 {
		rows = append(rows, homeRow{kind: rowHeading, heading: "My devices"})
		for _, p := range mine {
			rows = append(rows, homeRow{
				kind: rowPerson,
				key:  "person:" + p.Fingerprint,
				peer: p,
			})
		}
	}
	if len(people) > 0 {
		rows = append(rows, homeRow{kind: rowHeading, heading: "People"})
		for _, p := range people {
			rows = append(rows, homeRow{
				kind: rowPerson,
				key:  "person:" + p.Fingerprint,
				peer: p,
			})
		}
	}
	var tailnet []homeTailnet
	for _, t := range m.view.Tailnet {
		if t.Online {
			tailnet = append(tailnet, t)
		}
	}
	if len(m.view.Nearby) > 0 || len(tailnet) > 0 {
		rows = append(rows, homeRow{kind: rowHeading, heading: "Nearby"})
		for _, n := range m.view.Nearby {
			key := "nearby:" + n.Address
			if n.ID != "" {
				key = "nearby:" + n.ID
			}
			rows = append(rows, homeRow{
				kind:   rowNearby,
				key:    key,
				nearby: n,
			})
		}
		for _, t := range tailnet {
			rows = append(rows, homeRow{
				kind:    rowTailnet,
				key:     "tailnet:" + t.Name,
				tailnet: t,
			})
		}
	}
	groups := groupReceived(m.view.Received)
	if len(groups) > 0 {
		rows = append(rows, homeRow{kind: rowHeading, heading: "Received"})
		for _, g := range groups {
			rows = append(rows, g)
		}
	}

	m.rows = rows
	m.cursor = -1
	m.selectedKey = ""
	if prevKey != "" {
		for i, r := range rows {
			if r.kind != rowHeading && r.key == prevKey {
				m.cursor = i
				m.selectedKey = r.key
				m.keepCursorVisible()
				return
			}
		}
	}
	if prevCursor >= 0 {
		for i := min(prevCursor, len(rows)-1); i >= 0; i-- {
			if rows[i].kind != rowHeading {
				m.cursor = i
				m.selectedKey = rows[i].key
				m.keepCursorVisible()
				return
			}
		}
	}
	for i, r := range rows {
		if r.kind != rowHeading {
			m.cursor = i
			m.selectedKey = r.key
			break
		}
	}
	m.keepCursorVisible()
}

func groupReceived(items []homeReceived) []homeRow {
	var order []string
	grouped := make(map[string][]homeReceived)
	for _, item := range items {
		key := item.Path + "\x00" + item.Received
		if item.Kind == "file" && item.TransferKey != "" {
			key = receivedSuffixRe.ReplaceAllString(item.TransferKey, "")
		}
		if _, exists := grouped[key]; !exists {
			order = append(order, key)
		}
		grouped[key] = append(grouped[key], item)
	}
	rows := make([]homeRow, 0, len(order))
	for _, key := range order {
		list := grouped[key]
		first := list[0]
		name := receivedTitle(first)
		var totalSize int64
		for _, item := range list {
			totalSize += item.Size
		}
		rows = append(rows, homeRow{
			kind:        rowReceived,
			key:         "received:" + key,
			received:    first,
			items:       list,
			extraFiles:  len(list) - 1,
			totalSize:   totalSize,
			displayName: name,
		})
	}
	return rows
}

func (m homeModel) selectedRow() (homeRow, bool) {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return homeRow{}, false
	}
	row := m.rows[m.cursor]
	if row.kind == rowHeading {
		return homeRow{}, false
	}
	if m.selectedKey != "" && row.key != m.selectedKey {
		return homeRow{}, false
	}
	return row, true
}

func (m *homeModel) moveCursor(delta int) {
	if len(m.rows) == 0 {
		m.cursor = -1
		m.selectedKey = ""
		return
	}
	start := m.cursor
	if start < 0 || start >= len(m.rows) {
		if delta >= 0 {
			start = -1
		} else {
			start = len(m.rows)
		}
	}
	for i := start + delta; i >= 0 && i < len(m.rows); i += delta {
		if m.rows[i].kind != rowHeading {
			m.cursor = i
			m.selectedKey = m.rows[i].key
			m.keepCursorVisible()
			return
		}
	}
}

func (m homeModel) listVisibleHeight() int {
	reserved := 3 // header + rule + footer
	if m.showingOffLine() {
		reserved++
	}
	if m.pollErr != "" || m.actionErr != "" {
		reserved += len(m.noticeLines())
	}
	return max(1, m.displayHeight()-reserved)
}

func (m *homeModel) keepCursorVisible() {
	if len(m.rows) == 0 || m.cursor < 0 {
		m.scroll = 0
		return
	}
	visible := m.listVisibleHeight()
	if m.cursor < m.scroll {
		m.scroll = m.cursor
	}
	if m.cursor > 0 && m.rows[m.cursor-1].kind == rowHeading && m.cursor-1 < m.scroll {
		m.scroll = m.cursor - 1
	}
	if m.cursor >= m.scroll+visible {
		m.scroll = m.cursor - visible + 1
	}
	maxScroll := max(0, len(m.rows)-visible)
	m.scroll = min(max(0, m.scroll), maxScroll)
}

func (m *homeModel) closePrompt() {
	m.guardKeys()
	m.prompt = promptNone
	m.targetPeer = homePeer{}
	m.targetNearby = homeNearby{}
	m.targetLocalSend = false
	m.targetReceived = homeReceived{}
	m.targetAsk = homeSyncAsk{}
	m.targetTailnet = homeTailnet{}
	m.renameSelf = false
	m.renameFrom = ""
	m.receivedCount = 0
	m.receivedSize = 0
	m.input = ""
	m.completions = nil
	m.guestErr = ""
}

func (m homeModel) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.String() == "ctrl+c" {
		return m, tea.Quit
	}

	// Modal overlays strictly capture all keys; the list never reacts underneath.
	if m.showingSetup() {
		return m.handleSetupKey(k)
	}
	if m.showingFirstRun() {
		return m.handleFirstRunKey(k)
	}
	if m.showingPairing() {
		return m.handlePairingKey(k)
	}
	if m.showingIncoming() {
		return m.handleIncomingKey(k)
	}
	if m.showingSyncAsk() {
		return m.handleSyncAskKey(k)
	}
	switch m.prompt {
	case promptSendMenu:
		return m.handleSendMenuKey(k)
	case promptFiles:
		return m.handleFilesKey(k)
	case promptText:
		return m.handleTextKey(k)
	case promptReceived:
		return m.handleReceivedKey(k)
	case promptRename:
		return m.handleRenameKey(k)
	case promptFolder:
		return m.handleFolderKey(k)
	case promptSettings:
		return m.handleHomeSettingsKey(k)
	case promptGuest:
		return m.handleGuestKey(k)
	}

	if k.Paste || k.Alt {
		return m, nil
	}

	switch k.String() {
	case "q", "x":
		return m, tea.Quit
	case "j", "down":
		m.moveCursor(1)
		return m, nil
	case "k", "up":
		m.moveCursor(-1)
		return m, nil
	case "r":
		if m.showingOffLine() {
			m.actionErr = ""
			return m, m.postVisibility("visibility", client.VisibilityEveryone)
		}
		return m, nil
	case "g":
		if m.hasView {
			return m.openGuest()
		}
		return m, nil
	case "S":
		if m.hasView {
			return m.openHomeSettings()
		}
		return m, nil
	case "e":
		if row, ok := m.selectedRow(); ok && row.kind == rowPerson {
			return m.openRename(false, row.peer, personLabel(row.peer)), nil
		}
		return m, nil
	case "E":
		if m.hasView {
			return m.openRename(true, homePeer{}, cleanText(m.view.Self.Name)), nil
		}
		return m, nil
	case "d":
		if row, ok := m.selectedRow(); ok && row.kind == rowReceived {
			return m.hideReceived(row.items)
		}
		return m, nil
	case "D":
		return m.clearReceived()
	case "u":
		return m.restoreHidden()
	case "A":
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
		return m, nil
	case "enter":
		return m.activateSelected()
	}
	return m, nil
}

func (m homeModel) handleFirstRunKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.Paste || k.Alt || m.firstRunBusy {
		return m, nil
	}
	switch k.String() {
	case "y":
		m.firstRunBusy = true
		m.actionErr = ""
		return m, m.postVisibility("first-run", client.VisibilityEveryone)
	case "m":
		m.firstRunBusy = true
		m.actionErr = ""
		return m, m.postVisibility("first-run", client.VisibilityMine)
	case "n":
		m.firstRunBusy = true
		m.actionErr = ""
		return m, m.postVisibility("first-run", client.VisibilityOff)
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m homeModel) handlePairingKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := m.activePairing()
	if p == nil || k.Paste || k.Alt || m.pairBusy {
		return m, nil
	}
	key := k.String()
	// Enter never confirms or cancels pairing.
	if key == "enter" {
		return m, nil
	}
	if p.State == "compare" {
		if m.clock().Before(m.pairReadyAt) {
			return m, nil
		}
		switch key {
		case "m":
			m.pairBusy = true
			m.actionErr = ""
			return m, m.postAction("pair-confirm", p.ID, "pair/nearby/confirm", map[string]string{
				"id":   p.ID,
				"mode": "automatic",
			}, false)
		case "s":
			m.pairBusy = true
			m.actionErr = ""
			return m, m.postAction("pair-confirm", p.ID, "pair/nearby/confirm", map[string]string{
				"id":   p.ID,
				"mode": "manual",
			}, false)
		case "n", "esc":
			m.pairBusy = true
			m.actionErr = ""
			return m, m.postAction("pair-cancel", p.ID, "pair/nearby/cancel", map[string]string{
				"id": p.ID,
			}, false)
		}
		return m, nil
	}
	if key == "n" || key == "esc" {
		m.pairBusy = true
		m.actionErr = ""
		return m, m.postAction("pair-cancel", p.ID, "pair/nearby/cancel", map[string]string{
			"id": p.ID,
		}, false)
	}
	return m, nil
}

func (m homeModel) handleIncomingKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if len(m.view.Incoming) == 0 || k.Paste || k.Alt {
		return m, nil
	}
	key := k.String()
	// Enter never accepts or declines an incoming request.
	if key == "enter" {
		return m, nil
	}
	shown := m.view.Incoming[0]
	if shown.ID == "" || shown.ID != m.incomingID {
		return m, nil
	}
	if m.incomingBusyID != "" || m.clock().Before(m.incomingReadyAt) {
		return m, nil
	}
	switch key {
	case "a":
		m.incomingBusyID = shown.ID
		m.actionErr = ""
		return m, m.postAction("incoming", shown.ID, "incoming/decision", map[string]string{
			"id":     shown.ID,
			"action": "approve",
		}, false)
	case "d":
		m.incomingBusyID = shown.ID
		m.actionErr = ""
		return m, m.postAction("incoming", shown.ID, "incoming/decision", map[string]string{
			"id":     shown.ID,
			"action": "decline",
		}, false)
	}
	return m, nil
}

func (m homeModel) activateSelected() (tea.Model, tea.Cmd) {
	row, ok := m.selectedRow()
	if !ok {
		return m, nil
	}
	switch row.kind {
	case rowPerson:
		m.actionErr = ""
		m.prompt = promptSendMenu
		m.targetPeer = row.peer
		m.targetNearby = homeNearby{}
		m.targetLocalSend = false
		return m, nil
	case rowNearby:
		if row.nearby.App == "localsend" {
			if row.nearby.ID == "" {
				m.actionErr = "That device is no longer nearby"
				return m, nil
			}
			m.actionErr = ""
			m.prompt = promptSendMenu
			m.targetPeer = homePeer{}
			m.targetNearby = row.nearby
			m.targetLocalSend = true
			return m, nil
		}
		if m.pairBusy {
			return m, nil
		}
		m.pairBusy = true
		m.actionErr = ""
		return m, m.postAction("pair-start", "", "pair/nearby/start", map[string]string{
			"name":    row.nearby.Name,
			"address": row.nearby.Address,
			"card":    "",
		}, false)
	case rowReceived:
		m.actionErr = ""
		m.prompt = promptReceived
		m.targetReceived = row.received
		m.receivedCount = row.extraFiles + 1
		m.receivedSize = row.totalSize
		return m, nil
	case rowTailnet:
		m.actionErr = ""
		m.prompt = promptInstall
		m.targetTailnet = row.tailnet
		return m, nil
	}
	return m, nil
}

func (m homeModel) handleSendMenuKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.Paste || k.Alt {
		return m, nil
	}
	switch k.String() {
	case "esc":
		m.closePrompt()
		m.actionErr = ""
		return m, nil
	case "f", "1":
		m.prompt = promptFiles
		m.input = ""
		m.completions = nil
		m.actionErr = ""
		return m, nil
	case "t", "2":
		m.prompt = promptText
		m.input = ""
		m.completions = nil
		m.actionErr = ""
		return m, nil
	}
	return m, nil
}

func (m homeModel) handleFilesKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.sendBusy {
		return m, nil
	}
	if !k.Paste && !k.Alt {
		switch k.String() {
		case "esc":
			m.closePrompt()
			m.actionErr = ""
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
			raw := strings.TrimSpace(m.input)
			if raw == "" {
				m.actionErr = "Enter a file or folder path"
				return m, nil
			}
			abs, err := resolveSendPath(raw)
			if err != nil {
				m.actionErr = "Could not resolve that path"
				return m, nil
			}
			m.sendBusy = true
			m.actionErr = ""
			if m.targetLocalSend {
				return m, m.postLocalSend(m.targetNearby.ID, []string{abs}, "")
			}
			peer := m.targetPeer
			return m, m.postAction("send", "", "send", map[string]any{
				"peer":               peer.Name,
				"target_fingerprint": peer.Fingerprint,
				"paths":              []string{abs},
				"kind":               "file",
			}, false)
		}
	}
	if text := printableInput(k); text != "" {
		m.input += text
		m.completions = nil
	}
	return m, nil
}

func (m homeModel) handleTextKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.sendBusy {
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
			if m.input == "" {
				m.actionErr = "Enter a message to send"
				return m, nil
			}
			m.sendBusy = true
			m.actionErr = ""
			if m.targetLocalSend {
				return m, m.postLocalSend(m.targetNearby.ID, nil, m.input)
			}
			peer := m.targetPeer
			return m, m.postAction("send", "", "send", map[string]any{
				"peer":               peer.Name,
				"target_fingerprint": peer.Fingerprint,
				"text":               m.input,
				"kind":               "text",
			}, false)
		}
	}
	if text := printableInput(k); text != "" {
		m.input += text
	}
	return m, nil
}

func (m homeModel) handleReceivedKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.Paste || k.Alt {
		return m, nil
	}
	if k.String() == "esc" || k.String() == "q" || k.String() == "enter" {
		m.closePrompt()
	}
	return m, nil
}

func (m homeModel) updateAdvanced(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		if k.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if !k.Paste && !k.Alt && m.advanced.mode == "" && m.advanced.title == "Overview" {
			if k.String() == "esc" || k.String() == "q" || k.String() == "x" {
				m.advanced = nil
				m.guardKeys()
				if !m.polling {
					var cmd tea.Cmd
					m, cmd = m.startPoll(m.since)
					return m, cmd
				}
				return m, nil
			}
		}
	}
	updated, cmd := m.advanced.Update(msg)
	next := updated.(screen)
	m.advanced = &next
	return m, cmd
}

func (m homeModel) View() string {
	if m.advanced != nil {
		return m.advanced.View()
	}
	width := m.displayWidth()
	height := m.displayHeight()
	header := m.renderHeader(width)
	rule := truncateWidth(strings.Repeat("-", min(64, width)), width)

	var body []string
	var footer string

	switch {
	case m.down && !m.hasView:
		body = m.renderDownBody(width)
		footer = "q Quit"
	case !m.hasView:
		body = []string{"Connecting..."}
		footer = "q Quit"
	case m.showingSetup():
		body, footer = m.renderSetupBody(width)
	case m.showingFirstRun():
		body = m.renderFirstRunBody(width)
		footer = "y Turn on  m My devices only  n Not now  q Quit"
	case m.showingPairing():
		body, footer = m.renderPairingBody(width, height)
	case m.showingIncoming():
		body = m.renderIncomingBody(width)
		footer = "a Accept  d Decline"
	case m.showingSyncAsk():
		body = m.renderSyncAskBody(width)
		footer = "y Allow  n Not now"
	case m.prompt == promptSendMenu:
		body = m.renderSendMenuBody(width)
		footer = "f Files  t Text  esc Cancel"
	case m.prompt == promptFiles:
		body = m.renderFilesBody(width, height)
		footer = "tab Complete  enter Send  esc Cancel"
	case m.prompt == promptText:
		body = m.renderTextBody(width, height)
		footer = "enter Send  esc Cancel"
	case m.prompt == promptReceived:
		body = m.renderReceivedBody(width)
		footer = "esc Back"
	case m.prompt == promptRename:
		body = m.renderRenameBody(width)
		footer = "enter Save  esc Cancel"
	case m.prompt == promptFolder:
		body = m.renderFolderBody(width)
		footer = "enter Allow  esc Back"
	case m.prompt == promptInstall:
		body = m.renderInstallBody(width)
		footer = "esc Back"
	case m.prompt == promptSettings:
		body = m.renderHomeSettingsBody(width)
		footer = fitFooter([]string{"j/k Move", "enter Change", "r Refresh"}, "esc Back", width)
	case m.prompt == promptGuest:
		body, footer = m.renderGuestBody(width, height)
	default:
		body = m.renderListBody(width, height)
		footer = m.listFooter(width)
	}

	var lines []string
	lines = append(lines, header)
	lines = append(lines, rule)
	if m.prompt == promptNone && !m.showingFirstRun() && !m.showingPairing() && !m.showingIncoming() && !m.showingSyncAsk() && m.showingOffLine() {
		offLine := "Off · nothing can arrive · r Turn on"
		if width < 40 {
			offLine = "Off · r Turn on"
		}
		lines = append(lines, m.muted(truncateWidth(offLine, width)))
	}
	if !m.down || m.hasView {
		lines = append(lines, m.noticeLines()...)
	}

	maxBody := max(1, height-len(lines)-1)
	if len(body) > maxBody {
		body = body[:maxBody]
	}
	lines = append(lines, body...)
	for len(lines) < height-1 {
		lines = append(lines, "")
	}
	lines = append(lines, truncateWidth(footer, width))
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func (m homeModel) renderHeader(width int) string {
	title := productDisplayName
	if name := cleanText(m.view.Self.Name); name != "" {
		title += "  /  " + name
	}
	badge := ""
	if m.hasView && m.effectiveVisibility() != client.VisibilityOff && !m.view.Listening.Reachable {
		badge = "No network"
	}
	if badge != "" && displayWidth(badge)+4 < width {
		left := truncateWidth(title, width-displayWidth(badge)-2)
		gap := max(2, width-displayWidth(left)-displayWidth(badge))
		return m.accent(left) + strings.Repeat(" ", gap) + badge
	}
	return m.accent(truncateWidth(title, width))
}

func (m homeModel) noticeLines() []string {
	msg := m.pollErr
	if msg == "" {
		msg = m.actionErr
	}
	if msg == "" && m.typing() && m.asked() {
		msg = "Someone is asking. Finish here first."
	}
	if msg == "" {
		return nil
	}
	return wrapWidth(cleanText(msg), m.displayWidth())
}

func (m homeModel) listFooter(width int) string {
	items := []string{"j/k Move", "enter Select"}
	if m.canUndo() {
		items = append(items, "u Undo")
	}
	items = append(items, "g Phone", "S Settings")
	if row, ok := m.selectedRow(); ok {
		switch row.kind {
		case rowPerson:
			items = append(items, "e Rename")
		case rowReceived:
			items = append(items, "d Hide")
		}
	}
	if len(m.view.Received) > 0 {
		items = append(items, "D Clear list")
	}
	items = append(items, "E Rename this device", "A Advanced")
	return fitFooter(items, "q Quit", width)
}

func (m homeModel) renderDownBody(width int) []string {
	lines := []string{""}
	lines = append(lines, wrapWidth("MeDrop is not running", width)...)
	lines = append(lines, wrapWidth(homeDownHint, width)...)
	return lines
}

func (m homeModel) renderFirstRunBody(width int) []string {
	var lines []string
	lines = append(lines, "")
	lines = append(lines, m.accent(truncateWidth("Receive files here?", width)))
	if name := cleanText(m.view.Self.Name); name != "" {
		lines = append(lines, wrapWidth(fmt.Sprintf("People nearby will see %q.", name), width)...)
	}
	lines = append(lines, wrapWidth("You accept each time, unless it is one of your devices.", width)...)
	lines = append(lines, "")
	lines = append(lines, truncateWidth("y  Turn on", width))
	lines = append(lines, truncateWidth("m  My devices only", width))
	lines = append(lines, truncateWidth("n  Not now", width))
	return lines
}

var bigDigits = [10][5]string{
	{"███", "█ █", "█ █", "█ █", "███"},
	{" █ ", "██ ", " █ ", " █ ", "███"},
	{"███", "  █", "███", "█  ", "███"},
	{"███", "  █", "███", "  █", "███"},
	{"█ █", "█ █", "███", "  █", "  █"},
	{"███", "█  ", "███", "  █", "███"},
	{"███", "█  ", "███", "█ █", "███"},
	{"███", "  █", "  █", "  █", "  █"},
	{"███", "█ █", "███", "█ █", "███"},
	{"███", "█ █", "███", "  █", "███"},
}

func renderPairCode(code string, width, height int) []string {
	cleaned := cleanText(code)
	if len(cleaned) != 6 {
		return []string{truncateWidth(cleaned, width)}
	}
	for _, r := range cleaned {
		if r < '0' || r > '9' {
			return []string{truncateWidth(cleaned, width)}
		}
	}
	if width >= 27 && height >= 16 {
		rows := make([]string, 5)
		for row := 0; row < 5; row++ {
			var b strings.Builder
			for i := 0; i < 6; i++ {
				if i == 3 {
					b.WriteString("   ")
				} else if i > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(bigDigits[cleaned[i]-'0'][row])
			}
			rows[row] = b.String()
		}
		return rows
	}
	return []string{cleaned[:3] + " " + cleaned[3:]}
}

func (m homeModel) renderPairingBody(width, height int) ([]string, string) {
	p := m.activePairing()
	if p == nil {
		return nil, ""
	}
	var lines []string
	name := cleanText(p.Name)
	lines = append(lines, m.accent(truncateWidth(name, width)))
	if p.Code != "" && (p.State == "compare" || p.State == "waiting") {
		lines = append(lines, "")
		codeHeight := height - len(m.noticeLines())
		if width < 28 {
			codeHeight = 0
		}
		for _, row := range renderPairCode(p.Code, width, codeHeight) {
			lines = append(lines, m.accent(truncateWidth(row, width)))
		}
	}
	lines = append(lines, "")
	lines = append(lines, wrapWidth(pairStateText(p.State, p.Reason), width)...)
	switch p.State {
	case "compare":
		lines = append(lines, "")
		lines = append(lines, truncateWidth("m  Yes, it's mine", width))
		lines = append(lines, truncateWidth("s  Yes, it's someone else's", width))
		lines = append(lines, truncateWidth("n  No", width))
		return lines, "m Mine  s Someone else's  n No"
	case "connecting", "waiting":
		return lines, "n Cancel  esc Cancel"
	default:
		return lines, "n Close  esc Close"
	}
}

func pairStateText(state, reason string) string {
	switch state {
	case "connecting":
		return "Connecting"
	case "compare":
		return "Same code on both?"
	case "waiting":
		return "Now say yes on the other one"
	case "done":
		return "Connected"
	case "declined":
		return "Not connected"
	case "failed":
		switch reason {
		case "not reachable":
			return "Can't reach it. Use the same Wi-Fi, or Tailscale on both"
		case "a different device answered":
			return "A different device answered"
		case "busy, try again":
			return "It's busy. Try again in a moment"
		case "not open to new devices":
			return "Open Add a device on it, then try again"
		case "needs a newer version":
			return "Update MeDrop on that device first"
		default:
			return "Didn't connect"
		}
	default:
		return cleanText(state)
	}
}

func (m homeModel) renderIncomingBody(width int) []string {
	ask := m.view.Incoming[0]
	var lines []string
	lines = append(lines, "")
	lines = append(lines, m.accent(truncateWidth("Incoming request", width)))
	lines = append(lines, wrapWidth(incomingDescription(ask), width)...)
	lines = append(lines, "")
	lines = append(lines, truncateWidth("a  Accept", width))
	lines = append(lines, truncateWidth("d  Decline", width))
	return lines
}

func incomingDescription(ask homeIncoming) string {
	sender := cleanText(ask.Peer)
	if sender == "" {
		sender = "Someone"
	}
	total := ask.Bytes
	if total <= 0 {
		total = ask.Size
	}
	sizeText := formatBytes(total)
	if ask.Kind != "file" {
		return fmt.Sprintf("%s wants to send a message, %s", sender, sizeText)
	}
	if ask.Files > 1 {
		return fmt.Sprintf("%s wants to send %d files, %s", sender, ask.Files, sizeText)
	}
	name := cleanText(ask.Name)
	if name == "" {
		name = "1 file"
	}
	return fmt.Sprintf("%s wants to send %s, %s", sender, name, sizeText)
}

func (m homeModel) renderSendMenuBody(width int) []string {
	var lines []string
	lines = append(lines, "")
	lines = append(lines, m.accent(truncateWidth(m.targetDisplayName(), width)))
	if m.targetLocalSend {
		lines = append(lines, m.muted(truncateWidth("LocalSend", width)))
	} else if m.targetPeer.Presence == "away" {
		lines = append(lines, truncateWidth("Away, sends later", width))
	}
	lines = append(lines, "")
	lines = append(lines, truncateWidth("f  Files", width))
	lines = append(lines, truncateWidth("t  Text", width))
	return lines
}

func (m homeModel) renderFilesBody(width, height int) []string {
	var lines []string
	lines = append(lines, m.accent(truncateWidth("Send files to "+m.targetDisplayName(), width)))
	if height > 8+len(m.noticeLines()) {
		lines = append(lines, truncateWidth("Enter a file or folder path", width))
		lines = append(lines, "")
	}
	lines = append(lines, inputLine(m.input, width))
	if m.sendBusy {
		lines = append(lines, "", "Sending...")
	}
	if len(m.completions) > 0 {
		lines = append(lines, "")
		limit := min(len(m.completions), 6)
		for i := 0; i < limit; i++ {
			lines = append(lines, truncateWidth("  "+cleanText(m.completions[i]), width))
		}
		if len(m.completions) > limit {
			lines = append(lines, truncateWidth(fmt.Sprintf("  +%d more", len(m.completions)-limit), width))
		}
	}
	return lines
}

func (m homeModel) renderTextBody(width, height int) []string {
	var lines []string
	lines = append(lines, m.accent(truncateWidth("Send text to "+m.targetDisplayName(), width)))
	if height > 6+len(m.noticeLines()) {
		lines = append(lines, "")
	}
	lines = append(lines, inputLine(m.input, width))
	if m.sendBusy {
		lines = append(lines, "", "Sending...")
	}
	return lines
}

func (m homeModel) renderReceivedBody(width int) []string {
	item := m.targetReceived
	total := m.receivedSize
	if total <= 0 {
		total = item.Size
	}
	var lines []string
	lines = append(lines, m.accent(truncateWidth(receivedTitle(item), width)))
	lines = append(lines, "")
	lines = append(lines, wrapWidth("From: "+cleanText(item.Sender), width)...)
	if m.receivedCount > 1 {
		lines = append(lines, truncateWidth(fmt.Sprintf("Files: %d", m.receivedCount), width))
	}
	lines = append(lines, truncateWidth("Size: "+formatBytes(total), width))
	if item.Path != "" {
		lines = append(lines, wrapWidth("Saved: "+cleanText(item.Path), width)...)
	}
	return lines
}

func (m homeModel) renderListBody(width, height int) []string {
	if len(m.rows) == 0 {
		lines := []string{"", truncateWidth("No devices yet", width)}
		return append(lines, wrapWidth("Open MeDrop on your other device", width)...)
	}
	offExtra := 0
	if m.showingOffLine() {
		offExtra = 1
	}
	visible := max(1, height-3-offExtra-len(m.noticeLines()))
	start := min(max(0, m.scroll), max(0, len(m.rows)-visible))
	end := min(len(m.rows), start+visible)
	lines := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		row := m.rows[i]
		selected := i == m.cursor && row.kind != rowHeading
		switch row.kind {
		case rowHeading:
			lines = append(lines, m.accent(truncateWidth(row.heading, width)))
		case rowPerson:
			lines = append(lines, m.renderPersonRow(row.peer, selected, width))
		case rowNearby:
			prefix := "  "
			if selected {
				prefix = "> "
			}
			suffix := ""
			if row.nearby.App == "localsend" {
				st := m.localSendStatus(row.nearby)
				if st.hasProgress {
					barWidth := 10
					if width < 50 {
						barWidth = 6
					}
					suffix = renderProgressBar(st.progress, barWidth)
				}
				if st.note != "" {
					if suffix != "" {
						suffix += " "
					}
					suffix += st.note
				} else {
					suffix = "LocalSend"
				}
			}
			line := composeRow(prefix, cleanText(row.nearby.Name), suffix, width)
			if selected {
				line = m.accent(line)
			}
			lines = append(lines, line)
		case rowReceived:
			lines = append(lines, m.renderReceivedRow(row, selected, width))
		case rowTailnet:
			lines = append(lines, m.renderTailnetRow(row.tailnet, selected, width))
		}
	}
	return lines
}

func (m homeModel) renderPersonRow(p homePeer, selected bool, width int) string {
	prefix := "  "
	if selected {
		prefix = "> "
	}
	name := personLabel(p)
	st := peerStatus(p, m.view.Sending, m.sentHidden)
	suffix := ""
	if st.hasProgress {
		barWidth := 10
		if width < 50 {
			barWidth = 6
		}
		suffix = renderProgressBar(st.progress, barWidth)
	}
	if st.note != "" {
		if suffix != "" {
			suffix += " "
		}
		suffix += st.note
	} else if !st.hasProgress && p.Presence == "ready" && p.Via == "internet" {
		suffix = "Over the internet"
	}
	line := composeRow(prefix, name, suffix, width)
	if selected {
		return m.accent(line)
	}
	return line
}

func (m homeModel) renderReceivedRow(r homeRow, selected bool, width int) string {
	prefix := "  "
	if selected {
		prefix = "> "
	}
	name := r.displayName
	if r.extraFiles > 0 {
		name += fmt.Sprintf(" +%d", r.extraFiles)
	}
	sender := cleanText(r.received.Sender)
	line := composeRow(prefix, name, sender, width)
	if selected {
		return m.accent(line)
	}
	return line
}

func composeRow(prefix, name, suffix string, width int) string {
	if suffix == "" {
		return truncateWidth(prefix+name, width)
	}
	suffixW := displayWidth(suffix)
	prefixW := displayWidth(prefix)
	// On very narrow widths drop the suffix so the name remains readable and fits.
	if prefixW+suffixW+4 > width {
		return truncateWidth(prefix+name, width)
	}
	nameMax := width - prefixW - suffixW - 2
	left := prefix + truncateWidth(name, nameMax)
	gap := max(2, width-displayWidth(left)-suffixW)
	return left + strings.Repeat(" ", gap) + suffix
}

func renderProgressBar(progress float64, width int) string {
	if width <= 0 {
		return ""
	}
	var filled int
	if progress >= 1 {
		filled = width
	} else {
		filled = int(math.Floor(max(0, progress) * float64(width)))
		if filled >= width {
			filled = width - 1
		}
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func isActiveSend(s homeSend) bool {
	switch s.State {
	case "waiting", "asking", "sending", "paused":
		return true
	}
	return false
}

func isStoppedSend(s homeSend) bool {
	switch s.State {
	case "failed", "declined", "expired":
		return true
	}
	return false
}

// peerStatus computes the status label and progress for a single paired device.
// Sends are matched strictly by fingerprint, never by displayed name.
func peerStatus(p homePeer, sending []homeSend, hiddenDone map[string]bool) homeStatus {
	var jobs []homeSend
	var active []homeSend
	for _, s := range sending {
		if p.Fingerprint == "" || s.Fingerprint != p.Fingerprint {
			continue
		}
		jobs = append(jobs, s)
		if isActiveSend(s) {
			active = append(active, s)
		}
	}
	if len(active) > 0 {
		var total, done int64
		hasSending := false
		hasAsking := false
		allPaused := true
		for _, s := range active {
			total += s.Bytes
			done += s.Sent
			if s.State == "sending" {
				hasSending = true
			}
			if s.State == "asking" {
				hasAsking = true
			}
			if s.State != "paused" {
				allPaused = false
			}
		}
		progress := 0.0
		if total > 0 {
			progress = min(float64(done)/float64(total), 0.97)
		}
		switch {
		case hasSending:
			note := "Starting"
			if done > 0 {
				note = fmt.Sprintf("%d%%", int(progress*100))
			}
			return homeStatus{note: note, hasProgress: true, progress: progress}
		case hasAsking:
			return homeStatus{note: "Waiting for a yes", hasProgress: true, progress: progress}
		case allPaused:
			return homeStatus{note: "Paused", hasProgress: true, progress: progress}
		default:
			note := "Waiting"
			if p.Presence == "away" {
				note = "Away, sends later"
			}
			return homeStatus{note: note, hasProgress: true, progress: progress}
		}
	}
	if len(jobs) > 0 && jobs[0].State == "done" && !hiddenDone[jobs[0].ID] {
		note := "Sent"
		if jobs[0].Skipped > 0 {
			note = fmt.Sprintf("Sent, %d skipped", jobs[0].Skipped)
		}
		return homeStatus{note: note, hasProgress: true, progress: 1}
	}
	if len(jobs) > 0 && isStoppedSend(jobs[0]) {
		return homeStatus{note: sendProblemText(jobs[0]), bad: true}
	}
	if p.Presence == "away" {
		return homeStatus{note: "Away"}
	}
	return homeStatus{}
}

func sendProblemText(s homeSend) string {
	switch s.State {
	case "declined":
		return "Declined"
	case "expired":
		return "Took too long"
	}
	e := strings.ToLower(s.Error)
	switch {
	case s.Error == "no answer":
		return "No answer"
	case strings.HasPrefix(e, "source"), strings.HasPrefix(e, "snapshotted"), strings.HasPrefix(e, "no such file"), strings.HasPrefix(e, "cannot find"):
		return "The file changed"
	case strings.Contains(e, "dial"), strings.Contains(e, "connect"), strings.Contains(e, "timeout"), strings.Contains(e, "unreachable"), strings.Contains(e, "deadline"):
		return "Can't reach it"
	default:
		return "Did not send"
	}
}

func isTerminalPairing(state string) bool {
	return state == "done" || state == "declined" || state == "failed"
}

func receivedTitle(item homeReceived) string {
	if name := cleanText(item.Name); name != "" {
		return name
	}
	if item.Kind == "url" {
		return "Link"
	}
	if item.Kind != "file" {
		return "Text"
	}
	return "File"
}

func homeErrorText(err error) string {
	if client.IsNotAvailable(err) {
		return notAvailMsg
	}
	msg := cleanText(err.Error())
	lower := strings.ToLower(msg)
	switch {
	case msg == "":
		return "That didn't work"
	case strings.Contains(lower, "receiving is off"):
		return "Turn on receiving first"
	case strings.Contains(lower, "finish the current request"):
		return "Finish the other request first"
	case strings.Contains(lower, "not a pairing code"), strings.Contains(lower, "invalid address"):
		return "That code isn't from MeDrop"
	case strings.Contains(lower, "unsupported source"), strings.Contains(lower, "not a regular file"), strings.Contains(lower, "invalid filename"), strings.Contains(lower, "no regular files"):
		return "Some of that can't be sent"
	case strings.HasPrefix(lower, "daemon address"), strings.HasPrefix(lower, "daemon token"), strings.Contains(lower, "dial tcp"):
		return "MeDrop is not running"
	case strings.HasPrefix(lower, "daemon "), strings.HasPrefix(lower, "peer "), strings.Contains(lower, "\"http://"):
		return "That didn't work"
	}
	return msg
}

func formatBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	val := float64(n)
	step := 0
	for val >= 1000 && step < len(units)-1 {
		val /= 1000
		step++
	}
	if step == 0 {
		return fmt.Sprintf("%d B", n)
	}
	if val >= 10 || val == math.Trunc(val) {
		return fmt.Sprintf("%.0f %s", val, units[step])
	}
	return fmt.Sprintf("%.1f %s", val, units[step])
}

func inputLine(value string, width int) string {
	const prefix = "> "
	avail := max(1, width-displayWidth(prefix))
	shown := cleanText(value)
	runes := []rune(shown)
	for len(runes) > 0 && displayWidth(string(runes)) > avail {
		runes = runes[1:]
	}
	return prefix + string(runes)
}

func printableInput(k tea.KeyMsg) string {
	var raw string
	switch k.Type {
	case tea.KeyRunes:
		raw = string(k.Runes)
	case tea.KeySpace:
		raw = " "
	default:
		return ""
	}
	return cleanText(raw)
}

func resolveSendPath(raw string) (string, error) {
	if raw == "~" || strings.HasPrefix(raw, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if raw == "~" {
				raw = home
			} else {
				raw = filepath.Join(home, raw[2:])
			}
		}
	}
	return filepath.Abs(raw)
}

func completeLocalPath(input string) (string, []string) {
	raw := input
	tildePrefix := ""
	if raw == "~" || strings.HasPrefix(raw, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			tildePrefix = home
			if raw == "~" {
				raw = home + string(os.PathSeparator)
			} else {
				raw = filepath.Join(home, raw[2:])
				if strings.HasSuffix(input, string(os.PathSeparator)) {
					raw += string(os.PathSeparator)
				}
			}
		}
	}
	var dir, base string
	if raw == "" {
		dir, base = ".", ""
	} else if strings.HasSuffix(raw, string(os.PathSeparator)) {
		dir, base = raw, ""
	} else {
		dir, base = filepath.Dir(raw), filepath.Base(raw)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return input, nil
	}
	var matches []string
	showHidden := strings.HasPrefix(base, ".")
	for _, entry := range entries {
		name := entry.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		if strings.HasPrefix(name, base) {
			suffix := ""
			if entry.IsDir() {
				suffix = string(os.PathSeparator)
			}
			matches = append(matches, name+suffix)
		}
	}
	sort.Strings(matches)
	if len(matches) == 0 {
		return input, nil
	}
	common := longestCommonPrefix(matches)
	if common == "" {
		shown := raw
		if tildePrefix != "" && strings.HasPrefix(shown, tildePrefix) {
			shown = "~" + strings.TrimPrefix(shown, tildePrefix)
		}
		return shown, matches
	}
	completed := common
	if dir != "." || strings.HasPrefix(input, "./") {
		completed = filepath.Join(dir, strings.TrimSuffix(common, string(os.PathSeparator)))
		if strings.HasSuffix(common, string(os.PathSeparator)) {
			completed += string(os.PathSeparator)
		}
	}
	if tildePrefix != "" && strings.HasPrefix(completed, tildePrefix) {
		completed = "~" + strings.TrimPrefix(completed, tildePrefix)
	}
	if len(matches) == 1 {
		return completed, nil
	}
	return completed, matches
}

func longestCommonPrefix(items []string) string {
	if len(items) == 0 {
		return ""
	}
	prefix := []rune(items[0])
	for _, item := range items[1:] {
		runes := []rune(item)
		n := min(len(prefix), len(runes))
		i := 0
		for i < n && prefix[i] == runes[i] {
			i++
		}
		prefix = prefix[:i]
	}
	return string(prefix)
}

// cleanText removes ANSI/terminal escape sequences (CSI, OSC, DCS, SOS, PM, APC,
// and two-byte escapes), C0/C1 control characters, and Unicode format characters.
func cleanText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		ch := s[i]
		if ch == 0x1b {
			i = skipEscape(s, i+1)
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == 0x9b {
			i = skipCSI(s, i)
			continue
		}
		if r == 0x9d || r == 0x90 || r == 0x98 || r == 0x9e || r == 0x9f {
			i = skipStringEscape(s, i)
			continue
		}
		if r == utf8.RuneError && size == 1 {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func skipEscape(s string, i int) int {
	if i >= len(s) {
		return i
	}
	switch s[i] {
	case '[':
		return skipCSI(s, i+1)
	case ']', 'P', 'X', '^', '_':
		return skipStringEscape(s, i+1)
	default:
		return i + 1
	}
}

func skipCSI(s string, i int) int {
	for i < len(s) {
		c := s[i]
		i++
		if c >= 0x40 && c <= 0x7e {
			return i
		}
	}
	return i
}

func skipStringEscape(s string, i int) int {
	for i < len(s) {
		c := s[i]
		if c == 0x07 {
			return i + 1
		}
		if c == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
			return i + 2
		}
		if c == 0xc2 && i+1 < len(s) && s[i+1] == 0x9c {
			return i + 2
		}
		i++
	}
	return i
}

func runeDisplayWidth(r rune) int {
	if unicode.IsControl(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	switch {
	case (r >= 0x1100 && r <= 0x115f) ||
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0x303e) ||
		(r >= 0x3040 && r <= 0xa4cf) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1faff) ||
		(r >= 0x20000 && r <= 0x3fffd):
		return 2
	default:
		return 1
	}
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeDisplayWidth(r)
	}
	return w
}

func truncateWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if displayWidth(s) <= maxWidth {
		return s
	}
	if maxWidth == 1 {
		for _, r := range s {
			if rw := runeDisplayWidth(r); rw <= 1 && rw > 0 {
				return string(r)
			}
		}
		return ""
	}
	limit := maxWidth - 1
	w := 0
	var b strings.Builder
	for _, r := range s {
		rw := runeDisplayWidth(r)
		if w+rw > limit {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	b.WriteRune('…')
	return b.String()
}

func wrapWidth(s string, width int) []string {
	if width <= 0 {
		width = 80
	}
	if s == "" {
		return []string{""}
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	cur := ""
	curW := 0
	for _, word := range words {
		wordW := displayWidth(word)
		if cur == "" {
			if wordW <= width {
				cur = word
				curW = wordW
			} else {
				lines = append(lines, splitLongWord(word, width)...)
			}
			continue
		}
		if curW+1+wordW <= width {
			cur += " " + word
			curW += 1 + wordW
			continue
		}
		lines = append(lines, cur)
		if wordW <= width {
			cur = word
			curW = wordW
		} else {
			lines = append(lines, splitLongWord(word, width)...)
			cur = ""
			curW = 0
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func splitLongWord(word string, width int) []string {
	if width <= 0 {
		return []string{word}
	}
	var out []string
	var b strings.Builder
	w := 0
	for _, r := range word {
		rw := runeDisplayWidth(r)
		if rw > width && b.Len() == 0 {
			out = append(out, string(r))
			continue
		}
		if w+rw > width {
			out = append(out, b.String())
			b.Reset()
			w = 0
		}
		b.WriteRune(r)
		w += rw
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}
