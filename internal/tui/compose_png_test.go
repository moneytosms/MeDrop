package tui

import (
	"bytes"
	"deviceshare/internal/client"
	"deviceshare/internal/clipboard"
	"encoding/json"
	tea "github.com/charmbracelet/bubbletea"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestComposePNGFreezesBeforeReview(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	original := buf.Bytes()
	meta, err := clipboard.DescribePNG(original, clipboard.MaxPNGBytes)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	path := filepath.Join(state, "selected.png")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	pin := strings.Repeat("b", 64)
	var posts atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		if r.Method != "POST" || r.URL.Path != "/v1/clipboard/offer-png" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("unexpected request")
		}
		var q struct {
			Peer string `json:"peer"`
			Pin  string `json:"target_fingerprint"`
			PNG  []byte `json:"png"`
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.Peer != "desk" || q.Pin != pin || !bytes.Equal(q.PNG, original) {
			t.Error("not exact frozen PNG")
		}
		json.NewEncoder(w).Encode(client.ClipboardPNGOffer{OfferID: "offer", Expires: time.Now().Add(time.Minute), PNGMetadata: meta})
	}))
	defer h.Close()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, width: 80, height: 30, title: "Selected device", mode: "device", target: choice{Label: "desk", Value: "desk", Pin: pin}}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	step(key("M", false))
	step(key("6", false))
	step(key(path, true))
	prepare := step(tea.KeyMsg{Type: tea.KeyCtrlR})
	if prepare == nil || posts.Load() != 0 {
		t.Fatal("prepare not explicit")
	}
	step(prepare())
	if !strings.Contains(m.View(), pin) || !strings.Contains(m.View(), "2 x 3") || !strings.Contains(m.View(), meta.Digest) {
		t.Fatal("missing reviewed image metadata", m.View())
	}
	if err := os.WriteFile(path, []byte("changed after review"), 0600); err != nil {
		t.Fatal(err)
	}
	step(tea.WindowSizeMsg{Width: 30, Height: 7})
	if step(key("y", false)) != nil {
		t.Fatal("blind commit")
	}
	step(tea.WindowSizeMsg{Width: 80, Height: 30})
	if step(key("y", true)) != nil {
		t.Fatal("pasted commit")
	}
	cmd := step(key("y", false))
	if cmd == nil || step(key("y", false)) != nil {
		t.Fatal("expected one explicit submission")
	}
	step(cmd())
	if posts.Load() != 1 || !strings.Contains(m.View(), "Frozen PNG offer created") {
		t.Fatal(m.View())
	}
}
func TestComposePNGCancellationDiscardsPreparedReply(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "x.png")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	var m tea.Model = screen{ctx: t.Context(), state: t.TempDir(), width: 80, height: 30, title: "Selected device", mode: "device", target: choice{Label: "desk", Value: "desk", Pin: strings.Repeat("a", 64)}}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	step(key("M", false))
	step(key("6", false))
	step(key(path, true))
	prepare := step(tea.KeyMsg{Type: tea.KeyCtrlR})
	if prepare == nil {
		t.Fatal("no prepare")
	}
	r := prepare().(composeReply)
	if r.prepared == nil {
		t.Fatal(r.notice)
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	step(r)
	if _, ok := r.prepared.Metadata(); ok || m.(screen).mode == composeMode {
		t.Fatal("cancelled response retained snapshot")
	}
}
