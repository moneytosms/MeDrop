package tui

import (
	"context"
	tea "github.com/charmbracelet/bubbletea"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestBrowserShareTUIReviewLoopbackAndStop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var m tea.Model = screen{ctx: ctx, title: "Overview", width: 100, height: 28}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	if step(key("X", true)) != nil || m.(screen).mode == browserShareMode {
		t.Fatal("paste opened browser share")
	}
	step(key("X", false))
	step(key("t", false))
	secret := "<script>literal</script> & text"
	step(key(secret, true))
	step(enter)
	if !strings.Contains(m.View(), secret) || !strings.Contains(m.View(), "loopback-only") || strings.Contains(m.View(), "http://127.0.0.1:") {
		t.Fatal("incomplete review or premature capability", m.View())
	}
	if step(key("y", true)) != nil {
		t.Fatal("paste consent")
	}
	step(tea.WindowSizeMsg{Width: 45, Height: 12})
	if step(key("y", false)) != nil {
		t.Fatal("blind approval")
	}
	for i := 0; i < 50; i++ {
		step(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	step(tea.WindowSizeMsg{Width: 35, Height: 8})
	if step(key("y", false)) != nil {
		t.Fatal("tiny approval")
	}
	step(tea.WindowSizeMsg{Width: 100, Height: 28})
	cmd := step(key("y", false))
	if cmd == nil || step(key("y", false)) != nil {
		t.Fatal("expected one start")
	}
	monitor := step(cmd())
	if monitor == nil {
		t.Fatal("missing listener monitor", m.View())
	}
	d := m.(screen).browserShare
	if !validLoopbackCapability(d.link) || !strings.Contains(m.View(), d.link) || !d.expiry.After(time.Now()) || d.expiry.After(time.Now().Add(10*time.Minute)) {
		t.Fatal("invalid capability or deadline")
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, e := client.Get(d.link)
	if e != nil {
		t.Fatal(e)
	}
	body, e := io.ReadAll(resp.Body)
	resp.Body.Close()
	if e != nil || resp.StatusCode != 200 || strings.Contains(string(body), "<script>literal</script>") || !strings.Contains(string(body), "&lt;script&gt;literal&lt;/script&gt;") {
		t.Fatal("unsafe browser text or unavailable preview")
	}
	step(key("s", false))
	if strings.Contains(m.View(), d.link) {
		t.Fatal("capability remained visible after stop")
	}
	step(monitor())
	if !strings.Contains(m.View(), "Capability no longer active") {
		t.Fatal("listener stop not confirmed", m.View())
	}
	if r, e := client.Get(d.link); e == nil {
		r.Body.Close()
		t.Fatal("listener retained after stop")
	}
	step(key("r", false))
	step(key("u", false))
	step(key("javascript:alert(1)", true))
	step(enter)
	if m.(screen).browserShare.phase != "edit" {
		t.Fatal("invalid scheme reached review")
	}
	step(tea.KeyMsg{Type: tea.KeyCtrlU})
	step(key("https://example.invalid/docs?x=1&y=2", true))
	step(enter)
	cmd = step(key("y", false))
	if cmd == nil {
		t.Fatal("valid URL could not start")
	}
	monitor = step(cmd())
	d = m.(screen).browserShare
	resp, e = client.Get(d.link)
	if e != nil {
		t.Fatal(e)
	}
	body, e = io.ReadAll(resp.Body)
	resp.Body.Close()
	if e != nil || resp.StatusCode != 200 || !strings.Contains(string(body), "https://example.invalid/docs?x=1&amp;y=2") {
		t.Fatal("URL not inert explicit link")
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	step(monitor())
}
