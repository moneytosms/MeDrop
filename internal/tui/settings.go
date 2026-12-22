package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

const settingsMode = "settings"

var receivingPolicies = []string{"reject", "rename", "skip", "compare", "replace"}

type receivingOptions struct {
	ConflictPolicy      string `json:"conflict_policy"`
	DefaultDir          string `json:"default_dir"`
	PreserveTimes       bool   `json:"preserve_times"`
	PreservePermissions bool   `json:"preserve_permissions"`
}
type settingsEditor struct {
	current, draft receivingOptions
	field          int
	dirInput       string
	dirEditing     bool
	loaded, busy   bool
	notice         string
	peerReview     receivingPeerReview
	peerEdit       peerFolderEditor
}
type settingsReply struct {
	id         int
	cfg        receivingOptions
	err        error
	peerReview []string
	peerEdit   *peerFolderReply
}

func (m screen) openSettings() (screen, tea.Cmd) {
	m.mode, m.title, m.page = settingsMode, "Settings", 0
	m.choices = nil
	m.settings = settingsEditor{notice: "Reading receiving settings..."}
	return m.settingsCommand("GET", nil)
}
func (m screen) settingsCommand(method string, patch map[string]any) (screen, tea.Cmd) {
	m.request++
	m.settings.busy = true
	id, ctx, state := m.request, m.ctx, m.state
	return m, func() tea.Msg {
		var payload any
		if patch != nil {
			payload = map[string]any{"receiving": patch}
		}
		raw, err := client.Call(ctx, state, method, "config", payload)
		if err != nil {
			return settingsReply{id: id, err: err}
		}
		var reply struct {
			Receiving json.RawMessage `json:"receiving"`
		}
		var cfg receivingOptions
		if json.Unmarshal(raw, &reply) != nil || json.Unmarshal(reply.Receiving, &cfg) != nil || !slices.Contains(receivingPolicies, cfg.ConflictPolicy) {
			return settingsReply{id: id, err: errors.New("daemon returned invalid receiving settings")}
		}
		// A successful HTTP status does not prove the requested patch was saved.
		// Confirm only changed fields, preserving unrelated settings in the receipt.
		if patch != nil {
			var actual map[string]any
			if json.Unmarshal(reply.Receiving, &actual) != nil {
				return settingsReply{id: id, err: errors.New("daemon returned invalid receiving settings")}
			}
			for key, want := range patch {
				got, present := actual[key]
				if !present || got != want {
					return settingsReply{id: id, err: errors.New("daemon did not confirm the requested receiving settings")}
				}
			}
		}
		return settingsReply{id: id, cfg: cfg}
	}
}
func (m screen) applySettingsReply(r settingsReply) screen {
	if m.mode != settingsMode || r.id != m.request {
		return m
	}
	e := &m.settings
	if r.peerEdit != nil {
		return m.onPeerFolderReply(r.peerEdit)
	}
	if r.peerReview != nil {
		if e.peerReview.active {
			e.peerReview.lines, e.peerReview.offset = r.peerReview, 0
		}
		return m
	}
	e.busy = false
	if r.err != nil {
		prefix := "Could not read settings: "
		if e.loaded {
			prefix = "Save not confirmed: "
		}
		e.notice = prefix + strconv.QuoteToASCII(r.err.Error())
		return m
	}
	notice := ""
	if e.loaded {
		notice = "Receiving settings saved."
	}
	e.current, e.draft, e.loaded, e.notice = r.cfg, r.cfg, true, notice
	return m
}
func receivingChanges(base, draft receivingOptions) map[string]any {
	p := map[string]any{}
	if base.ConflictPolicy != draft.ConflictPolicy {
		p["conflict_policy"] = draft.ConflictPolicy
	}
	if base.DefaultDir != draft.DefaultDir {
		p["default_dir"] = draft.DefaultDir
	}
	if base.PreserveTimes != draft.PreserveTimes {
		p["preserve_times"] = draft.PreserveTimes
	}
	if base.PreservePermissions != draft.PreservePermissions {
		p["preserve_permissions"] = draft.PreservePermissions
	}
	return p
}
func validDirDraft(path string) bool {
	return path == "" || len(path) <= 4096 && filepath.IsAbs(path) && filepath.Clean(path) == path && filepath.Dir(path) != path && !strings.ContainsRune(path, 0)
}
func (m screen) settingsKey(key tea.KeyMsg) (screen, tea.Cmd) {
	e := &m.settings
	if key.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	if e.peerEdit.phase != "" {
		return m.peerFolderKey(key)
	}
	if e.peerReview.active {
		return m.receivingPeerReviewKey(key)
	}
	if e.busy && (e.loaded || key.Type != tea.KeyEsc) {
		return m, nil
	}
	if e.dirEditing {
		switch key.Type {
		case tea.KeyEsc:
			e.dirEditing, e.notice = false, ""
		case tea.KeyEnter:
			if !validDirDraft(e.dirInput) {
				e.notice = "Use a clean absolute path or leave it empty."
				return m, nil
			}
			e.draft.DefaultDir = e.dirInput
			e.dirEditing, e.notice = false, ""
		case tea.KeyCtrlU:
			e.dirInput = ""
		case tea.KeyBackspace:
			if _, size := utf8.DecodeLastRuneInString(e.dirInput); size > 0 {
				e.dirInput = e.dirInput[:len(e.dirInput)-size]
			}
		case tea.KeyRunes, tea.KeySpace:
			input := string(key.Runes)
			if key.Type == tea.KeySpace {
				input = " "
			}
			if len(e.dirInput)+len(input) <= 4096 && !strings.ContainsFunc(input, unicode.IsControl) {
				e.dirInput += input
			}
		}
		return m, nil
	}
	switch key.String() {
	case "esc":
		m.request++
		m.mode, m.title, m.body, m.page = "", "Overview", "Choose a view.", 0
		m.settings = settingsEditor{}
		return m, nil
	case "r":
		if !e.loaded || e.current == e.draft {
			return m.openSettings()
		}
	}
	if !e.loaded {
		return m, nil
	}
	switch key.String() {
	case "up", "k":
		e.field = max(0, e.field-1)
	case "down", "j":
		e.field = min(3, e.field+1)
	case "enter", "left", "right":
		switch e.field {
		case 0:
			i, step, n := slices.Index(receivingPolicies, e.draft.ConflictPolicy), 1, len(receivingPolicies)
			if key.Type == tea.KeyLeft {
				step = -1
			}
			e.draft.ConflictPolicy = receivingPolicies[(i+step+n)%n]
		case 1:
			if key.Type == tea.KeyEnter {
				e.dirEditing, e.dirInput = true, e.draft.DefaultDir
			}
		case 2:
			e.draft.PreserveTimes = !e.draft.PreserveTimes
		case 3:
			e.draft.PreservePermissions = !e.draft.PreservePermissions
		}
		e.notice = ""
	case "p":
		if e.current == e.draft {
			return m.openReceivingPeerReview()
		}
	case "s":
		patch := receivingChanges(e.current, e.draft)
		if len(patch) == 0 {
			e.notice = "No changes to save."
			return m, nil
		}
		e.notice = "Saving receiving settings..."
		return m.settingsCommand("POST", patch)
	}
	return m, nil
}
func (m screen) settingsView() string {
	e := m.settings
	if e.peerEdit.phase != "" {
		return m.peerFolderView()
	}
	if e.peerReview.active {
		return m.receivingPeerReviewView()
	}
	var b strings.Builder
	line := func(s string) { fmt.Fprintln(&b, m.fit(s)) }
	line("Settings / Receiving")
	if e.dirEditing {
		line("Default receiving folder")
		line("Empty uses daemon default.")
		quoted := strconv.QuoteToASCII(e.dirInput)
		if n := m.width - 5; n > 0 && len(quoted) > n {
			quoted = "..." + quoted[len(quoted)-n:]
		}
		line("> " + quoted)
		if e.notice != "" {
			line(e.notice)
		}
		line("enter Stage  esc Cancel")
		line("ctrl+u Clear folder")
		return b.String()
	}
	if e.loaded {
		dir := "(daemon default)"
		if e.draft.DefaultDir != "" {
			dir = strconv.QuoteToASCII(e.draft.DefaultDir)
		}
		rows := []string{"Conflict: " + e.draft.ConflictPolicy, "Folder: " + dir,
			"Keep times: " + strconv.FormatBool(e.draft.PreserveTimes),
			"Keep permissions: " + strconv.FormatBool(e.draft.PreservePermissions)}
		visible := len(rows)
		if m.height > 0 {
			reserve := 5
			if !e.busy && e.current == e.draft {
				reserve++
			}
			visible = min(visible, max(1, m.height-reserve))
		}
		start := min(e.field, len(rows)-visible)
		for i := start; i < start+visible; i++ {
			mark := "  "
			if i == e.field {
				mark = "> "
			}
			line(mark + rows[i])
		}
	}
	if e.notice != "" {
		line(e.notice)
	} else if e.loaded && e.draft.ConflictPolicy == "replace" {
		line("Replace may overwrite files.")
	} else if e.loaded && e.current != e.draft {
		line("Unsaved changes.")
	}
	if !e.busy {
		if e.loaded {
			line("j/k Move  enter Edit")
			line("s Save  esc Discard")
			if e.current == e.draft {
				line("p Peer folders")
			}
		} else {
			line("r Retry  esc Back")
		}
	}
	return b.String()
}
