package tui

import (
	"context"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestHomeFirstRunAndPairNeedsExplicitKey(t *testing.T) {
	m := homeModel{ctx: context.Background(), state: t.TempDir(), view: terminalHome{People: []homePerson{{Name: "Pontus", Mine: true}}, Nearby: []homeNearby{{Name: "Phone", Address: "127.0.0.1:47101"}}}}
	if got := m.View(); !strings.Contains(got, "Receive files here?") {
		t.Fatalf("first run prompt missing: %q", got)
	}
	if got := m.View(); strings.Contains(got, "\x1b") {
		t.Fatalf("unexpected escape in frame: %q", got)
	}
	m.view.Pairing = &homePairing{ID: "p", Name: "Phone", Code: "123456", State: "compare"}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if updated.(homeModel).view.Pairing.State != "compare" {
		t.Fatal("Enter confirmed pairing")
	}
}

func TestHomeFrames(t *testing.T) {
	old := os.Getenv("NO_COLOR")
	_ = os.Setenv("NO_COLOR", "1")
	defer os.Setenv("NO_COLOR", old)
	m := homeModel{view: terminalHome{People: []homePerson{{Name: "Helios", Mine: true}}, Nearby: []homeNearby{{Name: "Phone"}}, Received: []struct{ Name, Sender, Kind string }{{Name: "notes.txt", Sender: "Helios", Kind: "file"}}}}
	for _, size := range []struct{ w, h int }{{80, 24}, {40, 20}} {
		m.width, m.height = size.w, size.h
		frame := m.View()
		if !strings.Contains(frame, "My devices") || !strings.Contains(frame, "Nearby") || strings.Contains(frame, "\x1b") {
			t.Fatalf("bad %dx%d frame: %q", size.w, size.h, frame)
		}
		t.Logf("frame %dx%d:\n%s", size.w, size.h, frame)
	}
}

func TestHomeStripsRemoteControlCharacters(t *testing.T) {
	m := homeModel{view: terminalHome{Nearby: []homeNearby{{Name: "bad\x1b[31mname"}}}}
	if strings.Contains(m.View(), "\x1b") {
		t.Fatal("remote escape reached terminal")
	}
}
