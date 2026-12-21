package main

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestReviewedBatchRequiresExplicitInteractiveFlag(t *testing.T) {
	pin := strings.Repeat("a", 64)
	for _, args := range [][]string{
		{"sync", "--create-file", "foo", "--peer", "p", "--grant", "g", "."},
		{"sync", "--apply-create-batch", "--create-file", "foo", "--peer", "p", "--grant", "g", "--fingerprint", pin, "."},
		{"sync", "--apply-create-batch", "--create-file", "foo", "--create-file", "bar", "--dry-run", "--peer", "p", "--grant", "g", "--fingerprint", pin, "."},
	} {
		if err := run(context.Background(), args); err == nil || !strings.Contains(err.Error(), syncCreateBatchUsage) {
			t.Fatalf("malformed flags fell through: %v", err)
		}
	}
	if err := run(context.Background(), []string{"--json", "sync", "--apply-create-batch", "--create-file", "foo",
		"--create-file", "bar", "--peer", "p", "--fingerprint", pin, "--grant", "g", "."}); err == nil || !strings.Contains(err.Error(), "interactive terminal") {
		t.Fatalf("expected machine-mode refusal, got %v", err)
	}
}

func TestReviewedBatchNeedsFinalPageAndUnpastedY(t *testing.T) {
	m := syncCreateConfirmation{prompt: strings.Repeat("a\n", 16), action: "create reviewed files", width: 40, height: 12}
	y := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}
	if out, _ := m.Update(y); out.(syncCreateConfirmation).yes {
		t.Fatal("accepted before final page")
	}
	pages, _ := m.pages()
	m.page = len(pages) - 1
	if !strings.Contains(m.View(), "y: create reviewed files") {
		t.Fatal("missing batch confirmation action")
	}
	pasted := y
	pasted.Paste = true
	if out, _ := m.Update(pasted); out.(syncCreateConfirmation).yes {
		t.Fatal("accepted pasted input")
	}
	if out, cmd := m.Update(y); !out.(syncCreateConfirmation).yes || cmd == nil {
		t.Fatal("did not accept separately typed y")
	}
}
