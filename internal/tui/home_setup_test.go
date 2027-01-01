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

func TestLongInputAndErrorsStayReadable(t *testing.T) {
	m := homeModel{input: strings.Repeat("x", 90) + "END"}
	body, _ := m.renderSetupBody(80)
	if view := strings.Join(body, "\n"); !strings.Contains(view, "xxxEND") {
		t.Fatalf("typed end of the name is hidden:\n%s", view)
	}
	s := screen{width: 80, height: 24, mode: "inbox", body: strings.Repeat("reason ", 20) + "END"}
	if view := s.View(); !strings.Contains(view, "END") {
		t.Fatalf("error is cut off:\n%s", view)
	}
}
