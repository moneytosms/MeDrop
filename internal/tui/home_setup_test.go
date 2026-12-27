package tui

import (
	"context"
	"strings"
	"testing"

	"deviceshare/internal/client"
)

func TestArrivedCopyGoesToTheTerminalClipboard(t *testing.T) {
	t.Setenv("TMUX", "")
	var out strings.Builder
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.termOut = &out
	m.onSharedCopy(sharedCopyMsg{copy: client.SharedCopy{On: true, N: 1, Text: "old"}, after: -1})
	if out.Len() != 0 {
		t.Fatal("copied what was there before the app opened")
	}
	m.onSharedCopy(sharedCopyMsg{copy: client.SharedCopy{On: true, N: 2, Text: "hi"}, after: 1})
	if out.String() != "\x1b]52;c;aGk=\x07" {
		t.Fatalf("sequence %q", out.String())
	}
}
