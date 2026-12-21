package tui

import (
	"context"
	"strings"
	"testing"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func TestPreviewBatchSelectionDoesNotPrepareUntilSeparateConfirmation(t *testing.T) {
	var m tea.Model = screen{ctx: t.Context(), mode: syncDraftMode, width: 95, height: 24, syncDraft: syncDraft{phase: "result",
		grant: "scope", previewSource: t.TempDir(), peers: []syncDraftPeer{{Name: "peer", Pin: strings.Repeat("a", 64)}},
		previewCandidates: []syncPreviewCandidate{{name: "one", size: 5}, {name: "two", size: 8}, {name: "big", size: client.MaxReviewedCreateBytes}}}}
	next := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	key := func(v string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(v), Paste: paste}
	}
	space := tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	if next(key("B", true)) != nil || m.(screen).syncDraft.phase != "result" {
		t.Fatal("paste opened batch")
	}
	if next(key("B", false)) != nil || m.(screen).syncDraft.phase != "batch-pick" {
		t.Fatal(m.View())
	}
	next(key("j", false))
	next(space)
	next(key("j", false))
	next(space)
	if m.(screen).syncDraft.batch.selected[2] || next(enter) != nil || m.(screen).syncDraft.phase != "batch-pick" {
		t.Fatal("invalid selection accepted")
	}
	next(key("k", false))
	next(key("k", false))
	next(space)
	if next(enter) != nil || m.(screen).syncDraft.phase != "batch-confirm" {
		t.Fatal(m.View())
	}
	rows, total, ok := m.(screen).selectedPreviewBatch()
	if !ok || total != 13 || rows[0].name != "one" || rows[1].name != "two" {
		t.Fatal(rows, total)
	}
	if next(key("y", true)) != nil || next(enter) != nil {
		t.Fatal("unconfirmed prepare")
	}
	if next(key("y", false)) == nil || next(key("y", false)) != nil {
		t.Fatal("must issue one preparation")
	}
	next(tea.KeyMsg{Type: tea.KeyEsc})
	if m.(screen).syncDraft.phase != "result" {
		t.Fatal(m.View())
	}
}

func TestStoppingAnActivePreviewBatchRetainsResultScreen(t *testing.T) {
	for _, key := range []tea.KeyType{tea.KeyCtrlC, tea.KeyEsc} {
		ctx, cancel := context.WithCancel(t.Context())
		m := screen{ctx: t.Context(), mode: syncDraftMode, width: 95, height: 24, request: 11,
			syncDraft: syncDraft{phase: "batch-applying", batch: previewBatch{cancel: cancel}}}
		model, cmd := m.Update(tea.KeyMsg{Type: key})
		got := model.(screen)
		if cmd != nil || got.request != m.request || got.syncDraft.phase != "batch-applying" ||
			!got.syncDraft.batch.stopping || ctx.Err() != context.Canceled || !strings.Contains(got.View(), "may be unknown") {
			t.Fatalf("stop %v discarded the pending result: %s", key, got.View())
		}
		model, cmd = got.Update(tea.KeyMsg{Type: key})
		if cmd != nil || model.(screen).syncDraft.phase != "batch-applying" {
			t.Fatal("repeated stop exited before final result")
		}
		cancel()
	}
}
