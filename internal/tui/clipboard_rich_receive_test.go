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
)

func TestRichReceiveExactPinMetadataPNGAndTextAlternative(t *testing.T) {
	// Darwin often returns /var/folders/... via the /var symlink.
	// Real receiving paths deliberately reject symlinked parent components.
	// Use the actual fixture directory instead of relaxing production checks.
	state, fixtureErr := filepath.EvalSymlinks(t.TempDir())
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	state, fixtureErr = filepath.Abs(state)
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	pin := strings.Repeat("c", 64)
	ref := client.ClipboardFileRef{Name: "present.txt", SizeBytes: 42}
	refMeta, err := client.DescribeClipboardFileRef(ref)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	imageBytes := buf.Bytes()
	imageMeta, err := clipboard.DescribePNG(imageBytes, clipboard.MaxPNGBytes)
	if err != nil {
		t.Fatal(err)
	}
	literal := "<b>literal</b>\x1b[2J"
	textMeta, _ := clipboard.Describe("html", literal)
	var posts atomic.Int32
	var format atomic.Value
	format.Store("ref")
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		if r.Method == "GET" && r.URL.Path == "/v1/peers" {
			json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "desk", Pin: pin}})
			return
		}
		if r.Method != "POST" || r.URL.Path != "/v1/clipboard/pull" {
			t.Error("unexpected route")
			w.WriteHeader(404)
			return
		}
		posts.Add(1)
		var q map[string]any
		if json.NewDecoder(r.Body).Decode(&q) != nil || q["peer"] != "desk" || q["target_fingerprint"] != pin || len(q) != 3 {
			t.Error("wrong reviewed pin/capabilities")
		}
		switch format.Load().(string) {
		case "ref", "ref-trailing":
			if q["accept_file_ref"] != true {
				t.Error("missing ref capability")
			}
			json.NewEncoder(w).Encode(client.ClipboardFileRefPull{FileRef: &ref, Metadata: refMeta})
			if format.Load().(string) == "ref-trailing" {
				_, _ = w.Write([]byte("{}"))
			}
		case "png", "png-trailing":
			if q["accept_png"] != true {
				t.Error("missing png capability")
			}
			json.NewEncoder(w).Encode(struct {
				clipboard.PNGMetadata
				PNG []byte `json:"png"`
			}{imageMeta, imageBytes})
			if format.Load().(string) == "png-trailing" {
				_, _ = w.Write([]byte("{}"))
			}
		case "text":
			if q["accept_png"] != true {
				t.Error("missing additive png capability")
			}
			json.NewEncoder(w).Encode(struct {
				clipboard.Metadata
				Text string `json:"text"`
			}{textMeta, literal})
		}
	}))
	defer h.Close()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, title: "Overview", width: 100, height: 28}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	start := func(kind, path string) {
		t.Helper()
		cmd := step(key("U", false))
		if cmd == nil {
			t.Fatal("no receive mode")
		}
		step(cmd())
		step(enter)
		step(key(kind, false))
		if kind == "2" {
			step(key(path, true))
			step(enter)
		}
		if !strings.Contains(m.View(), pin) || !strings.Contains(m.View(), "not a checked generation") || !strings.Contains(m.View(), "literal text") {
			t.Fatal("incomplete legacy consent review", m.View())
		}
		if step(key("y", true)) != nil {
			t.Fatal("pasted approval")
		}
		step(tea.WindowSizeMsg{Width: 30, Height: 8})
		if step(key("y", false)) != nil {
			t.Fatal("blind approval")
		}
		step(tea.WindowSizeMsg{Width: 100, Height: 28})
	}
	confirm := func() {
		t.Helper()
		cmd := step(key("y", false))
		if cmd == nil || step(key("y", false)) != nil {
			t.Fatal("not single request")
		}
		step(cmd())
	}
	start("1", "")
	confirm()
	if posts.Load() != 1 || !strings.Contains(m.View(), ref.Name) || !strings.Contains(m.View(), "No file transferred") {
		t.Fatal(m.View())
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	format.Store("png")
	dest := filepath.Join(state, "existing.png")
	if err := os.WriteFile(dest, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	start("2", dest)
	confirm()
	got, _ := os.ReadFile(dest)
	if posts.Load() != 1 || string(got) != "original" || !strings.Contains(m.View(), "No offer requested") {
		t.Fatal("existing destination consumed offer or changed", m.View())
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	dest = filepath.Join(state, "new.png")
	start("2", dest)
	confirm()
	got, e := os.ReadFile(dest)
	if posts.Load() != 2 || e != nil || !bytes.Equal(got, imageBytes) || !strings.Contains(m.View(), "PNG saved without overwrite") {
		t.Fatal(m.View())
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	format.Store("text")
	dest = filepath.Join(state, "text-not-saved.png")
	start("2", dest)
	confirm()
	if posts.Load() != 3 || strings.Contains(m.View(), "<b>") || !strings.Contains(m.View(), "literal text alternative") {
		t.Fatal(m.View())
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("text saved as PNG")
	}
	step(key("p", false))
	if !strings.Contains(m.View(), "<b>literal</b>") || strings.Contains(m.View(), "\x1b") || !strings.Contains(m.View(), `\x1b`) {
		t.Fatal("unsafe text preview", m.View())
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	format.Store("ref-trailing")
	start("1", "")
	confirm()
	if posts.Load() != 4 || !strings.Contains(m.View(), "Receipt not confirmed") || strings.Contains(m.View(), ref.Name) {
		t.Fatal("trailing reference accepted", m.View())
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	format.Store("png-trailing")
	dest = filepath.Join(state, "trailing-not-saved.png")
	start("2", dest)
	confirm()
	if posts.Load() != 5 || !strings.Contains(m.View(), "Receipt not confirmed") {
		t.Fatal("trailing PNG accepted", m.View())
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("trailing PNG published")
	}
}
