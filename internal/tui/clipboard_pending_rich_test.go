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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCheckedRichTUIExactMetadataNoOverwriteAndStaleReceipt(t *testing.T) {
	var buf bytes.Buffer
	if e := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 3))); e != nil {
		t.Fatal(e)
	}
	imageBytes := buf.Bytes()
	p, e := clipboard.DescribePNG(imageBytes, clipboard.MaxPNGBytes)
	if e != nil {
		t.Fatal(e)
	}
	pngMeta := clipboard.RichPendingMeta{Metadata: clipboard.Metadata{Format: p.Format, Size: p.Size, Digest: p.Digest}, Width: p.Width, Height: p.Height}
	ref := client.ClipboardFileRef{Name: "report.txt", SizeBytes: 42}
	md, e := client.DescribeClipboardFileRef(ref)
	if e != nil {
		t.Fatal(e)
	}
	refMeta := clipboard.RichPendingMeta{Metadata: md, Name: ref.Name, SizeBytes: ref.SizeBytes}
	pin, gen := strings.Repeat("a", 64), strings.Repeat("b", 64)
	var attempts atomic.Int32
	var flavor atomic.Value
	flavor.Store("png")
	var stale atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "peer", Pin: pin}})
		case "POST /v1/clipboard/pending":
			json.NewEncoder(w).Encode(map[string]string{"state": "pending", "generation": gen})
		case "POST /v1/clipboard/inspect-pending-rich", "POST /v1/clipboard/accept-pending-rich":
			var q struct {
				Peer string
				Pin  string `json:"target_fingerprint"`
				clipboard.RichPendingRequest
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Peer != "peer" || q.Pin != pin || q.Generation != gen {
				t.Error("lost exact selection")
			}
			meta := pngMeta
			if flavor.Load() == "ref" {
				meta = refMeta
			}
			if r.URL.Path == "/v1/clipboard/inspect-pending-rich" {
				if q.Expected != nil {
					t.Error("inspect submitted expected metadata")
				}
				json.NewEncoder(w).Encode(clipboard.RichPendingResponse{State: "pending", Meta: &meta})
			} else {
				attempts.Add(1)
				if q.Expected == nil || *q.Expected != meta {
					t.Error("lost reviewed metadata")
				}
				if stale.Load() {
					json.NewEncoder(w).Encode(clipboard.RichPendingResponse{State: "unknown"})
					return
				}
				out := clipboard.RichPendingResponse{State: "accepted", Meta: &meta}
				if flavor.Load() == "png" {
					out.PNG = imageBytes
				}
				json.NewEncoder(w).Encode(out)
			}
		default:
			t.Error("unexpected route or fallback", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	state, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e = os.WriteFile(filepath.Join(state, n), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, title: "Overview", width: 100, height: 28}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	closePanel := func() { step(tea.KeyMsg{Type: tea.KeyEsc}); step(tea.WindowSizeMsg{Width: 100, Height: 28}) }
	review := func(path string) {
		t.Helper()
		load := step(key("O", false))
		step(load())
		step(enter)
		check := step(enter)
		step(check())
		if step(key("r", true)) != nil {
			t.Fatal("pasted inspect action")
		}
		inspect := step(key("r", false))
		if inspect == nil {
			t.Fatal("missing rich inspect")
		}
		step(inspect())
		v := m.View()
		meta := pngMeta
		if flavor.Load() == "ref" {
			meta = refMeta
		}
		if !strings.Contains(v, pin) || !strings.Contains(v, meta.Digest) || strings.Contains(v, gen) || !strings.Contains(v, "No text fallback") {
			t.Fatal("incomplete or unsafe metadata review", v)
		}
		if step(key("y", false)) != nil {
			t.Fatal("metadata inspection could consume")
		}
		step(enter)
		if path != "" {
			step(key(path, true))
			step(enter)
		}
		if path != "" && !strings.Contains(strings.ReplaceAll(m.View(), "\n", ""), strconv.QuoteToASCII(path)) {
			t.Fatal("destination missing from review", m.View())
		}
		if step(key("y", true)) != nil {
			t.Fatal("pasted consent")
		}
		step(tea.WindowSizeMsg{Width: 45, Height: 12})
		if step(key("y", false)) != nil {
			t.Fatal("blind consent")
		}
		for i := 0; i < 40; i++ {
			step(tea.KeyMsg{Type: tea.KeyPgDown})
		}
		step(tea.WindowSizeMsg{Width: 35, Height: 8})
		if step(key("y", false)) != nil {
			t.Fatal("tiny consent")
		}
		step(tea.WindowSizeMsg{Width: 100, Height: 28})
	}
	accept := func() {
		t.Helper()
		cmd := step(key("y", false))
		if cmd == nil || step(key("y", false)) != nil {
			t.Fatal("not a single exact attempt")
		}
		step(cmd())
	}
	dest := filepath.Join(state, "exists.png")
	if e = os.WriteFile(dest, []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	review(dest)
	accept()
	if attempts.Load() != 0 || !strings.Contains(m.View(), "No offer requested") {
		t.Fatal("existing destination consumed", m.View())
	}
	closePanel()
	dest = filepath.Join(state, "new.png")
	review(dest)
	accept()
	got, e := os.ReadFile(dest)
	if attempts.Load() != 1 || e != nil || !bytes.Equal(got, imageBytes) || !strings.Contains(m.View(), "saved without overwrite") {
		t.Fatal("PNG save", m.View())
	}
	closePanel()
	flavor.Store("ref")
	review("")
	accept()
	if attempts.Load() != 2 || !strings.Contains(m.View(), "No file transferred") {
		t.Fatal("reference metadata", m.View())
	}
	closePanel()
	review("")
	stale.Store(true)
	accept()
	if attempts.Load() != 3 || !strings.Contains(m.View(), "Acceptance unconfirmed") {
		t.Fatal("stale acceptance", m.View())
	}
}
