package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestResponsiveOverviewAndCompleteShortcutGuide(t *testing.T) {
	for _, size := range []struct{ width, height int }{{100, 24}, {40, 12}, {24, 12}} {
		m := screen{ctx: context.Background(), title: "Overview", width: size.width, height: size.height}
		view := m.View()
		assertFitsViewport(t, view, size.width, size.height)
		if !strings.Contains(view, "Overview") || !strings.Contains(view, "p Devices") || !strings.Contains(view, "? All shortcuts") {
			t.Fatalf("primary action or guide unavailable: %q", view)
		}
		n, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}, Paste: true})
		if cmd != nil || n.(screen).title != "Overview" {
			t.Fatal("paste entered guide")
		}
		n, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
		if cmd != nil || n.(screen).title != shortcutsTitle {
			t.Fatal("guide did not open locally")
		}
		guide := n.(screen)
		var visited strings.Builder
		for i := 0; i <= guide.menuMaxOffset()+1; i++ {
			page := guide.View()
			assertFitsViewport(t, page, size.width, size.height)
			visited.WriteString(page)
			n, c := guide.Update(tea.KeyMsg{Type: tea.KeyDown})
			if c != nil {
				t.Fatal("scrolling started an operation")
			}
			guide = n.(screen)
		}
		for _, action := range []string{"X Browser share", "Q Queue actions", "H Clipboard history", "g Sync overview", "K Inspect pairing card", "Z Archived inbox"} {
			if !strings.Contains(visited.String(), action) {
				t.Fatalf("guide hides %q at width %d", action, size.width)
			}
		}
		n, cmd = guide.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if cmd != nil || n.(screen).title != "Overview" {
			t.Fatal("guide did not return to overview")
		}
	}
}

func TestOverviewRetainsSafetyWarning(t *testing.T) {
	m := screen{title: "Overview", body: "Private offer cancellation was not confirmed; it may remain active until expiry.", width: 40, height: 12}
	view := m.View()
	assertFitsViewport(t, view, 40, 12)
	for _, part := range []string{"not confirmed", "until expiry"} {
		if !strings.Contains(strings.Join(strings.Fields(view), " "), part) {
			t.Fatalf("missing safety notice %q: %s", part, view)
		}
	}
}

func TestDevicePickerPaginationAndLiteralPairRefresh(t *testing.T) {
	m := screen{ctx: context.Background(), title: "devices", mode: "devices", width: 40, height: 12,
		choices: []choice{}}
	for i := 0; i < 20; i++ {
		m.choices = append(m.choices, choice{Label: "Desk " + strings.Repeat("a", i) + "\x1b", Value: string(rune('a' + i)), Pin: strings.Repeat("a", 64)})
	}
	for i := 0; i < 20; i++ {
		view := m.View()
		assertFitsViewport(t, view, 40, 12)
		if strings.Contains(view, "\x1b") || !strings.Contains(view, "> ") || strings.Contains(view, "Online") {
			t.Fatalf("unsafe or ambiguous list state: %q", view)
		}
		n, cmd := m.Update(tea.KeyMsg{Type: tea.KeyDown})
		if cmd != nil {
			t.Fatal("navigation started an operation")
		}
		m = n.(screen)
	}
	selected := m.choices[m.page]
	n, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got := n.(screen)
	if cmd != nil || got.target.Value != selected.Value || got.target.Pin != selected.Pin || got.page != 0 {
		t.Fatalf("selected wrong peer: %#v", got.target)
	}
	assertFitsViewport(t, got.View(), 40, 12)
	for _, runeKey := range []rune{'P', 'r'} {
		n, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{runeKey}, Paste: true})
		if cmd != nil || n.(screen).mode != "devices" {
			t.Fatal("paste triggered picker action")
		}
	}
	n, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'P'}})
	if n.(screen).mode != "trust" {
		t.Fatal("pairing draft did not open")
	}
	n, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if cmd == nil || n.(screen).mode != "devices" || len(n.(screen).choices) != 0 {
		t.Fatal("refresh retained stale targets")
	}
}

func TestLongDeviceDetailsScrollWithoutChangingIdentity(t *testing.T) {
	name := strings.Repeat("Long  device name ", 8) + "\x1b"
	m := screen{mode: "device", title: "Selected device", target: choice{Label: name, Value: "desk", Pin: strings.Repeat("a", 64)}, width: 24, height: 12}
	var seen strings.Builder
	for i := 0; i <= m.selectedDeviceMaxOffset()+1; i++ {
		view := m.View()
		assertFitsViewport(t, view, 24, 12)
		if !strings.Contains(view, "f File / folder") || !strings.Contains(view, "esc Back to devices") {
			t.Fatal(view)
		}
		if strings.Contains(view, "\x1b") {
			t.Fatalf("label injected an escape: %q", view)
		}
		seen.WriteString(view)
		n, cmd := m.Update(tea.KeyMsg{Type: tea.KeyDown})
		if cmd != nil || n.(screen).target.Value != "desk" {
			t.Fatal("scrolling changed identity")
		}
		m = n.(screen)
	}
	if !strings.Contains(seen.String(), `\x1b"`) {
		t.Fatal("could not scroll to the literal end of the name")
	}
}

func assertFitsViewport(t *testing.T, view string, width, height int) {
	t.Helper()
	// Bubble Tea counts even a final empty line against the viewport.
	rows := strings.Split(view, "\n")
	if len(rows) > height {
		t.Fatalf("height %d > %d: %q", len(rows), height, view)
	}
	for _, row := range rows {
		if len([]rune(row)) > width {
			t.Fatalf("width exceeded: %q", row)
		}
	}
}
