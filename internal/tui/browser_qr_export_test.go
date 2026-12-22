package tui

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/skip2/go-qrcode"
)

func TestBrowserQRExportExplicitActiveCapabilityNoOverwriteAndStop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var m tea.Model = screen{ctx: ctx, title: "Overview", width: 100, height: 28}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	step(key("X", false))
	step(key("t", false))
	step(key("fixture text", true))
	step(enter)
	start := step(key("y", false))
	if start == nil {
		t.Fatal("no browser share")
	}
	monitor := step(start())
	if monitor == nil {
		t.Fatal("no active listener")
	}
	link := m.(screen).browserShare.link
	if !validLoopbackCapability(link) || !strings.Contains(m.View(), "q Review save QR PNG") {
		t.Fatal("missing active QR shortcut", m.View())
	}
	if step(key("q", true)) != nil || m.(screen).browserShare.phase != "active" {
		t.Fatal("pasted QR shortcut")
	}
	dir := t.TempDir()
	existing := filepath.Join(dir, "exists.png")
	if e := os.WriteFile(existing, []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	review := func(path string) {
		t.Helper()
		step(key("q", false))
		step(key(path, true))
		step(enter)
		v := strings.ReplaceAll(m.View(), "\n", "")
		if !strings.Contains(v, "Destination: "+strconv.QuoteToASCII(path)) || !strings.Contains(v, "not by another phone or computer") || strings.Contains(v, link) {
			t.Fatal("QR review absent or capability displayed", v)
		}
		if step(key("y", true)) != nil {
			t.Fatal("pasted QR consent")
		}
		step(tea.WindowSizeMsg{Width: 45, Height: 12})
		if step(key("y", false)) != nil {
			t.Fatal("blind QR approval")
		}
		for i := 0; i < 50; i++ {
			step(tea.KeyMsg{Type: tea.KeyPgDown})
		}
		step(tea.WindowSizeMsg{Width: 30, Height: 7})
		if step(key("y", false)) != nil {
			t.Fatal("tiny QR approval")
		}
		step(tea.WindowSizeMsg{Width: 100, Height: 28})
	}
	confirm := func() tea.Cmd {
		t.Helper()
		cmd := step(key("y", false))
		if cmd == nil || step(key("y", false)) != nil {
			t.Fatal("not exact single save", m.View())
		}
		return cmd
	}
	review(existing)
	step(confirm()())
	if got, e := os.ReadFile(existing); e != nil || string(got) != "keep" || !strings.Contains(m.View(), "QR not saved") {
		t.Fatal("existing image overwritten or falsely confirmed", m.View())
	}
	dest := filepath.Join(dir, "new.png")
	review(dest)
	if _, e := os.Stat(dest); !os.IsNotExist(e) {
		t.Fatal("QR created before approval")
	}
	step(confirm()())
	want, e := qrcode.Encode(link, qrcode.Medium, 384)
	if e != nil {
		t.Fatal(e)
	}
	got, e := os.ReadFile(dest)
	if e != nil || !bytes.Equal(got, want) || !strings.Contains(m.View(), "QR saved without overwrite") {
		t.Fatal("wrong capability image or missing receipt", m.View())
	}
	if runtime.GOOS != "windows" {
		info, e := os.Stat(dest)
		if e != nil || info.Mode().Perm() != 0600 {
			t.Fatal("QR not private")
		}
	}
	late := filepath.Join(dir, "late.png")
	review(late)
	write := confirm()
	step(tea.KeyMsg{Type: tea.KeyEsc})
	step(monitor())
	step(write())
	if _, e = os.Stat(late); !os.IsNotExist(e) || strings.Contains(m.View(), link) || !strings.Contains(m.View(), "Capability no longer active") {
		t.Fatal("stopped capability exported or stale action revived share", m.View())
	}
}
