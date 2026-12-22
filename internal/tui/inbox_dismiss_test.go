package tui

import (
	"context"
	"strings"
	"testing"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func TestInboxDismissReview(t *testing.T) {
	item := client.InboxReceipt{Key: strings.Repeat("a", 64) + "-" + strings.Repeat("b", 64) + "-0", Digest: strings.Repeat("c", 64), Name: "report\x1b\n", Sender: "sender", Size: 4}
	m := screen{ctx: context.Background(), mode: "inbox", width: 80, height: 30, choices: []choice{{Receipt: &item}}}
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	next, cmd := m.Update(key('d'))
	if cmd != nil || next.(screen).mode != inboxDismissMode {
		t.Fatal("dismiss did not enter review")
	}
	if view := next.View(); strings.Contains(view, "\x1b") || !strings.Contains(view, "retain saved bytes") || !strings.Contains(view, item.Digest) {
		t.Fatalf("unsafe/incomplete review %q", view)
	}
	// The review is an immutable copy and cannot be retargeted.
	item.Digest = strings.Repeat("f", 64)
	if next.(screen).inboxTarget.Receipt.Digest == item.Digest {
		t.Fatal("review retained mutable pointer")
	}
	for _, k := range []tea.KeyMsg{{Type: tea.KeyEnter}, {Type: tea.KeyRunes, Runes: []rune{'y'}, Paste: true}} {
		next, cmd = next.Update(k)
		if cmd != nil || next.(screen).mode != inboxDismissMode {
			t.Fatal("non-confirmation dispatched")
		}
	}
	next, _ = next.Update(tea.WindowSizeMsg{Width: 30, Height: 5})
	next, cmd = next.Update(key('y'))
	if cmd != nil || next.(screen).mode != inboxDismissMode || !strings.Contains(next.View(), "Enlarge") {
		t.Fatal("blind confirmation")
	}
	next, _ = next.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	next, cmd = next.Update(key('y'))
	if cmd == nil || next.(screen).mode != inboxDismissWorking || next.(screen).inboxTarget.Receipt != nil {
		t.Fatal("did not dispatch reviewed item")
	}
	next, again := next.Update(key('y'))
	if again != nil {
		t.Fatal("repeated confirmation")
	}
	next, _ = next.Update(inboxDismissDone{id: next.(screen).request, confirmed: false})
	if !strings.Contains(next.View(), "Could not confirm") || strings.Contains(next.View(), "Dismissed from inbox") {
		t.Fatal("uncertain result announced success")
	}
	next, cmd = m.Update(key('d'))
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd == nil || next.(screen).mode != "inbox" || next.(screen).inboxTarget.Receipt != nil {
		t.Fatal("cancel failed to clear draft")
	}
}
