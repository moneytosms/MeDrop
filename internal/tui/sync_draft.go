package tui

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const syncDraftMode = "Sync dry run"

var syncDraftGrant = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,47}$`)

type syncDraftPeer struct {
	Name string `json:"name"`
	Pin  string `json:"fingerprint"`
}
type syncDraft struct {
	receiptLookup                bool
	receiptID                    string
	receiptCancel                context.CancelFunc
	pausedWatch                  bool
	oneCreate                    bool
	applyCreate                  *applyCreateDraft
	createName                   string
	createAs                     string
	copyAs                       bool
	createPage                   int
	previewLines                 []string
	previewPage                  int
	previewPickIndex             int
	batch                        previewBatch
	previewCandidates            []syncPreviewCandidate
	previewSource                string
	peers                        []syncDraftPeer
	index                        int
	phase, grant, source, notice string
}
type syncDraftResult struct {
	id           int
	peers        []syncDraftPeer
	notice       string
	previewLines []string
	candidates   []syncPreviewCandidate
}

func (m screen) openSyncDraft() (screen, tea.Cmd) {
	m.mode = syncDraftMode
	m.syncDraft = syncDraft{phase: "loading"}
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		raw, err := client.Call(c, state, http.MethodGet, "peers", nil)
		var found []syncDraftPeer
		if err != nil || json.Unmarshal(raw, &found) != nil {
			return syncDraftResult{id: id, notice: "Paired device list unavailable."}
		}
		rows := []syncDraftPeer{}
		for _, p := range found {
			if _, err := hex.DecodeString(p.Pin); err == nil && len(p.Pin) == 64 && p.Name != "" && len(p.Name) <= 100 {
				rows = append(rows, p)
			}
		}
		if len(rows) == 0 {
			return syncDraftResult{id: id, notice: "No eligible paired devices."}
		}
		return syncDraftResult{id: id, peers: rows}
	}
}

func (m screen) runSyncDraft() (screen, tea.Cmd) {
	d := m.syncDraft
	if d.index < 0 || d.index >= len(d.peers) || !syncDraftGrant.MatchString(d.grant) {
		return m, nil
	}
	source, err := filepath.Abs(strings.TrimSpace(d.source))
	if err != nil || strings.TrimSpace(d.source) == "" || filepath.Dir(source) == source {
		return m, nil
	}
	p := d.peers[d.index]
	m.request++
	id, ctx, state := m.request, m.ctx, m.state
	m.syncDraft.phase, m.syncDraft.notice, m.syncDraft.previewSource = "working", "", source
	return m, func() tea.Msg {
		raw, err := client.Call(ctx, state, http.MethodPost, "sync", map[string]any{"peer": p.Name, "target_fingerprint": p.Pin, "grant": d.grant, "source": source, "dry_run": true})
		if err != nil {
			return syncDraftResult{id: id, notice: syncPreviewUnavailable}
		}
		lines, notice, candidates := decodeSyncPreview(raw)
		return syncDraftResult{id: id, notice: notice, previewLines: lines, candidates: candidates}
	}
}

func (m screen) onSyncDraft(r syncDraftResult) screen {
	if m.mode != syncDraftMode || m.request != r.id {
		return m
	}
	if m.syncDraft.phase == "loading" {
		m.syncDraft.peers = r.peers
		if len(r.peers) > 0 {
			m.syncDraft.phase = "choose"
			return m
		}
	}
	m.syncDraft.phase, m.syncDraft.notice, m.syncDraft.createPage = "result", r.notice, 0
	m.syncDraft.previewLines, m.syncDraft.previewPage = r.previewLines, 0
	m.syncDraft.previewCandidates, m.syncDraft.previewPickIndex = r.candidates, 0
	return m
}

func (m screen) syncDraftKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.syncDraft.receiptLookup {
		return m.createReceiptKey(key)
	}
	if m.syncDraft.phase == "batch-applying" && !key.Paste &&
		(key.Type == tea.KeyCtrlC || key.Type == tea.KeyEsc) {
		return m.stopPreviewBatch(), nil
	}
	if key.String() == "ctrl+c" {
		m.endApplyCreate()
		m.endPreviewBatch()
		return m, tea.Quit
	}
	if strings.HasPrefix(m.syncDraft.phase, "batch-") {
		return m.previewBatchKey(key)
	}
	if key.String() == "esc" {
		if m.syncDraft.phase == "preview-pick" && !key.Paste {
			m.syncDraft.phase = "result"
			return m, nil
		}
		if m.syncDraft.applyCreate != nil && m.syncDraft.phase == "applying" {
			return m, nil
		}
		m.endApplyCreate()
		return m.loadSyncReview()
	}
	d := &m.syncDraft
	if d.oneCreate {
		switch d.phase {
		case "apply-review", "preparing", "applying":
			return m.applyCreateKey(key)
		case "source", "basename", "destination", "confirm", "result":
			return m.oneCreateKey(key)
		}
	}
	switch d.phase {
	case "choose":
		switch key.String() {
		case "j", "down":
			if d.index+1 < len(d.peers) {
				d.index++
			}
		case "k", "up":
			if d.index > 0 {
				d.index--
			}
		case "enter":
			if len(d.peers) > 0 {
				d.phase = "grant"
			}
		}
	case "grant", "source":
		field, cap := &d.grant, 48
		if d.phase == "source" {
			field, cap = &d.source, 4096
		}
		switch key.Type {
		case tea.KeyEnter:
			if d.phase == "grant" {
				if syncDraftGrant.MatchString(d.grant) {
					d.phase, d.notice = "source", ""
				} else {
					d.notice = "Enter a valid recipient grant name."
				}
			} else {
				source, err := filepath.Abs(strings.TrimSpace(d.source))
				if err != nil || strings.TrimSpace(d.source) == "" || filepath.Dir(source) == source {
					d.notice = "Choose a local folder other than a filesystem root."
				} else {
					if d.pausedWatch {
						d.source = source
					}
					d.phase, d.notice = "confirm", ""
				}
			}
		case tea.KeyBackspace, tea.KeyCtrlH:
			if len(*field) > 0 {
				_, sz := utf8.DecodeLastRuneInString(*field)
				*field = (*field)[:len(*field)-sz]
			}
		case tea.KeyRunes, tea.KeySpace:
			add := key.String()
			if len(*field)+len(add) <= cap && !strings.ContainsFunc(add, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
				*field += add
			}
		}
	case "preview-pick":
		return m.syncPreviewPickKey(key), nil
	case "result":
		if !key.Paste && key.Type == tea.KeyRunes && string(key.Runes) == "B" && m.previewCanBatch() {
			d.phase, d.batch = "batch-pick", previewBatch{}
			return m, nil
		}
		if !key.Paste && key.Type == tea.KeyRunes && string(key.Runes) == "p" && m.previewCanPick() && m.applyCreateFits() {
			m.syncDraft.phase, m.syncDraft.previewPickIndex = "preview-pick", 0
			return m, nil
		}
		return m.syncPreviewScroll(key), nil
	case "confirm":
		if key.String() == "y" {
			if d.pausedWatch {
				return m.createPausedWatch()
			}
			return m.runSyncDraft()
		}
		if key.String() == "n" {
			d.phase = "source"
		}
	}
	return m, nil
}

func (m screen) syncDraftView() string {
	d := m.syncDraft
	if d.receiptLookup {
		return m.createReceiptView()
	}
	if d.oneCreate {
		return m.oneCreateView()
	}
	if strings.HasPrefix(d.phase, "batch-") {
		return m.previewBatchView()
	}
	if d.phase == "preview-pick" {
		return m.syncPreviewPickView()
	}
	if d.phase == "result" && len(d.previewLines) > 0 {
		return m.syncPreviewView()
	}
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	if d.pausedWatch {
		line("New paused sync watch")
	} else {
		line(syncDraftMode)
	}
	for _, n := range strings.Split(d.notice, "\n") {
		if n != "" {
			line(n)
		}
	}
	switch d.phase {
	case "loading":
		line("Reading paired devices...")
	case "choose":
		line("Device: " + strconv.QuoteToASCII(d.peers[d.index].Name))
		line("j/k Choose  Enter Select")
	case "grant":
		line("Grant name supplied by recipient:")
		line(strconv.QuoteToASCII(d.grant))
		line("Enter Continue")
	case "source":
		line("Local source folder:")
		line(strconv.QuoteToASCII(d.source))
		line("Enter Review")
	case "confirm":
		if d.pausedWatch {
			if lines, ok := m.pausedWatchReview(); ok {
				for _, item := range lines {
					line(item)
				}
				line("y Save paused   n Edit")
			} else {
				line("Enlarge terminal to review.")
				line("n Edit")
			}
			break
		}
		p := d.peers[d.index]
		line("Recipient: " + strconv.QuoteToASCII(p.Name))
		line("Grant: " + strconv.QuoteToASCII(d.grant))
		line("Folder: " + strconv.QuoteToASCII(d.source))
		line("Contacts recipient with relative paths for comparison.")
		line("No files will be uploaded or deleted.")
		line("y Preview   n Edit")
	case "working":
		if d.pausedWatch {
			line("Saving paused schedule. No sync will start.")
		} else {
			line("Comparing. No file writes.")
		}
	}
	line("esc Back")
	return b.String()
}
