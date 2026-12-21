package tui

import (
	"context"
	"strings"
	"testing"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func TestInboxSaveKeysAndUntrustedLabel(t *testing.T) {
	next, cmd := (screen{ctx: context.Background(), width: 46}).Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
	if cmd == nil || next.(screen).mode != "inbox" {
		t.Fatal("i did not open selectable inbox")
	}
	next, _ = next.Update(selection{id: next.(screen).request, mode: "inbox", choices: []choice{{
		Label: "report\x1b[31m", Receipt: &client.InboxReceipt{Key: "selected"},
	}}})
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil || next.(screen).mode != "inbox save" {
		t.Fatal("selecting a receipt must open a draft without saving")
	}
	if view := next.View(); strings.Contains(view, "\x1b") || !strings.Contains(view, "Destination file") {
		t.Fatalf("unsafe or missing draft UI: %q", view)
	}
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Fatal("empty destination started a save")
	}
	next, _ = next.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("copy ä\x1b")})
	next, _ = next.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if got := next.(screen).inboxDestination; got != "copy " {
		t.Fatalf("destination was %q", got)
	}
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd == nil || next.(screen).mode != "inbox" || next.(screen).inboxTarget.Receipt != nil {
		t.Fatal("escape did not discard the draft")
	}
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'I'}})
	if cmd == nil || next.(screen).title != "inbox" || next.(screen).mode != "" {
		t.Fatal("I did not preserve inbox details")
	}
}
