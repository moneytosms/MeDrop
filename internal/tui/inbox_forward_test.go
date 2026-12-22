package tui

import (
	"context"
	"strings"
	"testing"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func TestInboxForwardReviewExactRecipient(t *testing.T) {
	item := client.InboxReceipt{Key: strings.Repeat("a", 64) + "-" + strings.Repeat("b", 64) + "-0", Digest: strings.Repeat("c", 64), Name: "sample\x1b", Sender: "origin", Size: 4}
	pin := strings.Repeat("d", 64)
	m := screen{ctx: context.Background(), width: 160, height: 40, mode: "inbox", choices: []choice{{Receipt: &item}}}
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	next, cmd := m.Update(key('f'))
	if cmd == nil || next.(screen).mode != inboxForwardPeerMode {
		t.Fatal("forward did not request paired devices")
	}
	id := next.(screen).request
	next, _ = next.Update(selection{id: id, mode: inboxForwardPeerMode, choices: []choice{{Label: "desk\x1b", Value: "desk", Pin: pin}}})
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil || next.(screen).mode != inboxForwardReviewMode {
		t.Fatal("destination selection dispatched instead of review")
	}
	view := next.View()
	if strings.Contains(view, "\x1b") || !strings.Contains(view, pin) || !strings.Contains(view, item.Digest) || !strings.Contains(view, item.Key) || !strings.Contains(view, "original remains") {
		t.Fatalf("unsafe incomplete review: %q", view)
	}
	item.Digest = strings.Repeat("f", 64)
	if next.(screen).inboxTarget.Receipt.Digest == item.Digest {
		t.Fatal("review retained mutable item")
	}
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}, Paste: true})
	if cmd != nil {
		t.Fatal("pasted confirmation")
	}
	next, _ = next.Update(tea.WindowSizeMsg{Width: 30, Height: 5})
	next, cmd = next.Update(key('y'))
	if cmd != nil || !strings.Contains(next.View(), "Enlarge") {
		t.Fatal("blind confirmation")
	}
	next, _ = next.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	next, cmd = next.Update(key('y'))
	if cmd == nil || next.(screen).mode != inboxForwardWorkingMode || next.(screen).inboxTarget.Receipt != nil {
		t.Fatal("approved review did not dispatch")
	}
	next, cmd = next.Update(key('y'))
	if cmd != nil {
		t.Fatal("repeat forward")
	}
	next, _ = next.Update(inboxForwardDone{id: next.(screen).request})
	if !strings.Contains(next.View(), "queue not confirmed") || strings.Contains(next.View(), "Forward queued:") {
		t.Fatal("unconfirmed queue reported success")
	}
	next, cmd = m.Update(key('f'))
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd == nil || next.(screen).mode != "inbox" || next.(screen).inboxTarget.Receipt != nil {
		t.Fatal("cancel retained inbox target")
	}
}
