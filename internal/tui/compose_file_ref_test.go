package tui

import (
	"deviceshare/internal/client"
	"encoding/json"
	tea "github.com/charmbracelet/bubbletea"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestComposeFileReferenceDoesNotReadOrSendFile(t *testing.T) {
	pin := strings.Repeat("a", 64)
	ref := client.ClipboardFileRef{Name: "not-on-disk.txt", SizeBytes: 1234}
	meta, err := client.DescribeClipboardFileRef(ref)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/v1/clipboard/offer-file-ref" {
			t.Error("unexpected route")
		}
		var q struct {
			Peer string                  `json:"peer"`
			Pin  string                  `json:"target_fingerprint"`
			Ref  client.ClipboardFileRef `json:"file_ref"`
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.Peer != "desk" || q.Pin != pin || q.Ref != ref {
			t.Errorf("bad reference request %#v", q)
		}
		json.NewEncoder(w).Encode(client.ClipboardFileRefOffer{OfferID: "offer", Expires: time.Now().Add(time.Minute), Metadata: meta})
	}))
	defer h.Close()
	state := t.TempDir()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, width: 80, height: 24, title: "Selected device", mode: "device", target: choice{Label: "desk", Value: "desk", Pin: pin}}
	step := func(s string, paste bool) tea.Cmd {
		var c tea.Cmd
		m, c = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste})
		return c
	}
	step("M", false)
	step("5", false)
	step("not-on-disk.txt\n1234", true)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	if !strings.Contains(m.View(), "not-on-disk.txt") || !strings.Contains(m.View(), "1234") || !strings.Contains(m.View(), pin) || !strings.Contains(m.View(), "Metadata only") || calls.Load() != 0 {
		t.Fatal(m.View())
	}
	if step("y", true) != nil {
		t.Fatal("pasted confirm")
	}
	cmd := step("y", false)
	if cmd == nil {
		t.Fatal("no submit")
	}
	m, _ = m.Update(cmd())
	if calls.Load() != 1 || !strings.Contains(m.View(), "no file sent") {
		t.Fatal(m.View())
	}
}
func TestComposeFileReferenceRejectsPathAndNoncanonicalSize(t *testing.T) {
	for _, s := range []string{"/etc/passwd\n1", "..\n2", "a.txt\n-1", "a.txt\n+1", "a.txt\n01", "a.txt\n1\n2", "NUL\n1"} {
		if _, err := parseComposeFileRef(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
