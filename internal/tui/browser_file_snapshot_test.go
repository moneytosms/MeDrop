package tui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	tea "github.com/charmbracelet/bubbletea"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestBrowserFileSnapshotReviewExactBytesAndCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	path := filepath.Join(t.TempDir(), "chosen.txt")
	original := []byte("original frozen bytes")
	if e := os.WriteFile(path, original, 0600); e != nil {
		t.Fatal(e)
	}
	var m tea.Model = screen{ctx: ctx, title: "Overview", width: 100, height: 28}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	step(key("X", false))
	step(key("f", false))
	step(key(path, true))
	prepare := step(tea.KeyMsg{Type: tea.KeyEnter})
	if prepare == nil || m.(screen).browserShare.phase != "preparing" {
		t.Fatal("no async file review")
	}
	step(prepare())
	digest := sha256.Sum256(original)
	v := strings.ReplaceAll(m.View(), "\n", "")
	if !strings.Contains(v, strconv.QuoteToASCII(path)) || !strings.Contains(v, hex.EncodeToString(digest[:])) || !strings.Contains(v, "original will not be reopened") {
		t.Fatal("missing frozen review", v)
	}
	if e := os.WriteFile(path, []byte("replacement source"), 0600); e != nil {
		t.Fatal(e)
	}
	if step(key("y", true)) != nil {
		t.Fatal("paste approved snapshot")
	}
	cmd := step(key("y", false))
	if cmd == nil {
		t.Fatal("no reviewed file share", m.View())
	}
	monitor := step(cmd())
	d := m.(screen).browserShare
	if monitor == nil || !validLoopbackCapability(d.link) {
		t.Fatal("invalid link")
	}
	c := http.Client{Timeout: 2 * time.Second}
	res, e := c.Get(d.link + "?download=1")
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(res.Body)
	res.Body.Close()
	if e != nil || res.StatusCode != 200 || !bytes.Equal(got, original) {
		t.Fatal("changed source was served")
	}
	step(tea.KeyMsg{Type: tea.KeyCtrlC})
	step(monitor())
	if !strings.Contains(m.View(), "Capability no longer active") {
		t.Fatal("stop did not finish")
	}
	if r, e := c.Get(d.link); e == nil {
		r.Body.Close()
		t.Fatal("listener stayed active")
	}
	s, e := freezeBrowserFile(ctx, path)
	if e != nil {
		t.Fatal(e)
	}
	staged, cleanup, e := stageBrowserFile(ctx, s)
	if e != nil {
		t.Fatal(e)
	}
	dir := filepath.Dir(staged)
	cleanup()
	if _, e = os.Stat(staged); !os.IsNotExist(e) {
		t.Fatal("snapshot left behind")
	}
	if _, e = os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("private stage directory left behind")
	}
	oversized := filepath.Join(t.TempDir(), "big.bin")
	f, e := os.Create(oversized)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Truncate(browserFileMax + 1); e != nil {
		t.Fatal(e)
	}
	f.Close()
	if _, e = freezeBrowserFile(ctx, oversized); e == nil {
		t.Fatal("oversized file accepted")
	}
}
