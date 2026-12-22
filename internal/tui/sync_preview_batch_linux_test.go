package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

func TestPreviewReviewedBatchDismissesOnlyOnExplicitKey(t *testing.T) {
	for _, key := range []tea.KeyMsg{{Type: tea.KeyEsc}, {Type: tea.KeyRunes, Runes: []rune{'n'}}} {
		t.Run(key.String(), func(t *testing.T) {
			token := strings.Repeat("c", 64)
			q := client.ReviewedCreateBatchRequest{Peer: "peer", Pin: strings.Repeat("a", 64), Grant: "scope", Revision: strings.Repeat("b", 64), Items: []client.ReviewedCreateBatchItem{
				{Name: "one", Size: 1, Digest: strings.Repeat("d", 64)}, {Name: "two", Size: 1, Digest: strings.Repeat("e", 64)},
			}}
			var deletes atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/sync/prepare-create-batch" || r.Header.Get("Authorization") != "Bearer local" {
					t.Error("wrong route or auth")
					w.WriteHeader(400)
					return
				}
				switch r.Method {
				case http.MethodPost:
					_ = json.NewEncoder(w).Encode(struct {
						client.ReviewedCreateBatchRequest
						Token   string    `json:"token"`
						Expires time.Time `json:"expires_at"`
						IDs     []string  `json:"result_ids"`
					}{q, token, time.Now().Add(time.Minute), []string{strings.Repeat("a", 32), strings.Repeat("b", 32)}})
				case http.MethodDelete:
					deletes.Add(1)
					if r.Header.Get("X-Sync-Create-Token") != token || r.ContentLength != 0 {
						t.Error("wrong dismissal")
					}
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Error("unexpected apply")
					w.WriteHeader(400)
				}
			}))
			defer s.Close()
			state := t.TempDir()
			for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "local"} {
				if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			ticket, err := client.PrepareReviewedCreateBatch(t.Context(), state, q)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			data := [][]byte{{1}, {2}}
			m := screen{ctx: t.Context(), mode: syncDraftMode, state: state, width: 60, height: 18, request: 1, syncDraft: syncDraft{phase: "batch-review", batch: previewBatch{cancel: cancel, prepared: &previewBatchPrepared{id: 1, selection: q, ticket: ticket, bytes: &previewBatchBytes{data: data}, ctx: ctx}}}}
			_, cmd := m.previewBatchKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}, Paste: true})
			if cmd != nil || deletes.Load() != 0 || ctx.Err() != nil {
				t.Fatal("paste dismissed review")
			}
			next, cmd := m.previewBatchKey(key)
			if next.syncDraft.phase != "result" || cmd == nil || ctx.Err() == nil || data[0][0] != 0 || data[1][0] != 0 || deletes.Load() != 0 {
				t.Fatal("local dismissal did not clear review before cleanup")
			}
			cmd()
			_, cmd = next.previewBatchKey(key)
			if deletes.Load() != 1 || cmd != nil {
				t.Fatal("repeated cleanup")
			}
		})
	}
}
