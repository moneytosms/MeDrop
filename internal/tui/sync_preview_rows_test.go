package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSyncPreviewRowsBoundAndEscapeUntrustedNames(t *testing.T) {
	rawNames := []string{"a/with\x1b[2J\n\u202e.txt", "/private/name", "../private/name", strings.Repeat("😭", 160)}
	files := []map[string]any{}
	for _, name := range rawNames {
		files = append(files, map[string]any{"path": name, "status": "create", "bytes": 14})
	}
	for i := len(files); i < maxSyncPreviewRows+2; i++ {
		files = append(files, map[string]any{"path": fmt.Sprintf("file%d", i), "status": "unchanged", "bytes": 0})
	}
	in, _ := json.Marshal(map[string]any{"files": files, "bytes": 56})
	lines, notice, _ := decodeSyncPreview(in)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{fmt.Sprintf("Create 4, update 0, unchanged %d.", len(files)-4),
		"Full-file estimate: 56 bytes.", "No files sent or deleted.",
		fmt.Sprintf("Showing first %d files; 2 more not shown.", maxSyncPreviewRows),
		`create | 14 bytes | "a/with\x1b[2J\n\u202e.txt"`, "create | 14 bytes | [name unavailable]",
		"[name truncated]", fmt.Sprintf("unchanged | 0 bytes | %q", fmt.Sprintf("file%d", maxSyncPreviewRows-1)),
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q", want)
		}
	}
	if notice != "" || len(lines) != maxSyncPreviewRows+5 || strings.ContainsAny(joined, "\x1b\u202e") ||
		strings.Contains(joined, "/private/name") || strings.Contains(joined, fmt.Sprintf("file%d", maxSyncPreviewRows)) {
		t.Fatal("preview exceeded bounds or showed unsafe path")
	}
	for _, invalid := range []string{
		`{"files":[{"status":"delete","bytes":0,"path":"secret"}],"bytes":0}`,
		`{"files":[{"status":"create","bytes":-1,"path":"secret"}],"bytes":0}`,
		`{"files":[],"deleted":["secret"],"bytes":0}`,
		`{"files":[],"error":"secret","bytes":0}`,
	} {
		rows, n, _ := decodeSyncPreview([]byte(invalid))
		if rows != nil || n != syncPreviewUnavailable {
			t.Errorf("unexpected invalid preview: %v %q", rows, n)
		}
	}
}

func TestSyncPreviewRowsScrollAndResizeWithoutAnAction(t *testing.T) {
	orig := []string{"summary", "No files sent or deleted.", "create | 4 bytes | \"folder/short.txt\"",
		"update | 9 bytes | \"folder/next.txt\"", "unchanged | 0 bytes | \"folder/last.txt\""}
	var m tea.Model = screen{width: 19, height: 7, mode: syncDraftMode,
		syncDraft: syncDraft{phase: "result", previewLines: orig}}
	key := func(s string) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
	advance := func(k tea.Msg) {
		t.Helper()
		var c tea.Cmd
		m, c = m.Update(k)
		if c != nil {
			t.Fatal("preview scrolled or confirmed an action")
		}
		for _, line := range strings.Split(m.View(), "\n") {
			if len(line) > m.(screen).width {
				t.Fatalf("line overflow: %q", line)
			}
		}
	}
	if !strings.Contains(m.View(), "summary") || strings.Contains(m.View(), "last.txt") {
		t.Fatal(m.View())
	}
	for range 6 {
		advance(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	if !strings.Contains(m.View(), "last.txt") || strings.Contains(m.View(), "summary") {
		t.Fatal(m.View())
	}
	paste := key("j")
	paste.Paste = true
	at := m.(screen).syncDraft.previewPage
	advance(paste)
	advance(key("A"))
	advance(key("y"))
	advance(tea.KeyMsg{Type: tea.KeyEnter})
	if m.(screen).syncDraft.previewPage != at {
		t.Fatal("paste or an unrelated key changed preview")
	}
	advance(tea.WindowSizeMsg{Width: 12, Height: 5})
	if !strings.Contains(m.View(), "summary") || strings.Contains(m.View(), "last.txt") {
		t.Fatal(m.View())
	}
}
