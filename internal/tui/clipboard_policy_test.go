package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestClipboardPolicyIsExplicitAndNeverDisplaysPin(t *testing.T) {
	var calls, pauses, configReads atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.RequestURI() == "/v1/config" {
			if r.Header.Get("Authorization") != "Bearer fixture" || r.ContentLength != 0 {
				t.Error("unexpected config request")
			}
			configReads.Add(1)
			fmt.Fprint(w, `{"clipboard":{"max_payload_bytes":1048576,"sync_images":true,"sync_html":false,"sync_file_refs":true,"excluded_apps":["hidden-config-label"]}}`)
			return
		}
		var q map[string]string
		if r.Method != http.MethodPost || r.URL.Path != "/v1/clipboard/auto" || r.Header.Get("Authorization") != "Bearer fixture" ||
			json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 1 {
			t.Error("unexpected policy request")
			http.Error(w, "private failure", 400)
			return
		}
		calls.Add(1)
		switch q["action"] {
		case "status":
		case "pause":
			pauses.Add(1)
		default:
			t.Error("unexpected mutation")
		}
		fmt.Fprintf(w, `{"auto_sync":true,"paused":%t,"peer":"phone\u001b[31m","target_eligible":true,"runtime":"not_implemented","runtime_reason":"source_provenance_unavailable","fingerprint":"private-pin"}`, pauses.Load() > 0)
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	m := screen{ctx: context.Background(), state: state, title: "Overview", width: 80}
	loading, load := m.Update(key('C'))
	if load == nil {
		t.Fatal("C did not open policy")
	}
	if _, cmd := loading.Update(key('p')); cmd != nil {
		t.Fatal("pause before status read")
	}
	reply := load()
	ready, _ := loading.Update(reply)
	view := ready.View()
	if calls.Load() != 1 || pauses.Load() != 0 || configReads.Load() != 1 || !strings.Contains(view, "Native watcher unavailable.") ||
		strings.Contains(view, "private-pin") || strings.Contains(view, "\x1b") || !strings.Contains(view, `phone\x1b`) {
		t.Fatalf("unexpected policy state: %q", view)
	}
	for _, expected := range []string{"Text or literal HTML: 64 KiB max", "HTTP(S) URL: 2 KiB max",
		"File reference: name and size only, no file bytes", "PNG: protocol max 8 MiB", "Local PNG setting: 1 MiB",
		"Auto text policy cap: 64 KiB", "Saved auto formats:\nImages: on\nHTML: off\nFile references: on", "This watcher does not read the clipboard."} {
		if !strings.Contains(view, expected) {
			t.Errorf("missing %q: %q", expected, view)
		}
	}
	if strings.Contains(view, "hidden-config-label") || strings.Contains(view, "No automatic clipboard reads.") {
		t.Fatalf("policy view leaked config or made a system-wide claim: %q", view)
	}
	for _, forbidden := range []rune{'u', 'y'} {
		if _, cmd := ready.Update(key(forbidden)); cmd != nil {
			t.Fatal("unsupported policy mutation")
		}
	}
	narrow, _ := ready.Update(tea.WindowSizeMsg{Width: 48, Height: 24})
	if !strings.Contains(narrow.View(), "Saved auto formats:\nImages: on\nHTML: off\nFile references: on") {
		t.Fatalf("terminal resize hid a format: %q", narrow.View())
	}
	small, _ := ready.Update(tea.WindowSizeMsg{Width: 48, Height: 8})
	assertViewport := func(model tea.Model, width, height int) {
		t.Helper()
		rows := strings.Split(strings.TrimSuffix(model.View(), "\n"), "\n")
		if len(rows) > height {
			t.Fatalf("height overflow: %d lines", len(rows))
		}
		for _, row := range rows {
			if len(row) > width {
				t.Fatalf("width overflow: %q", row)
			}
		}
	}
	assertViewport(small, 48, 8)
	if !strings.Contains(small.View(), "Policy: enabled") || !strings.Contains(small.View(), "p Pause") || !strings.Contains(small.View(), "r Refresh  esc Back") {
		t.Fatal("missing policy or controls")
	}
	for range 30 {
		var cmd tea.Cmd
		small, cmd = small.Update(key('j'))
		if cmd != nil {
			t.Fatal("scroll made a network request")
		}
		assertViewport(small, 48, 8)
	}
	if !strings.Contains(small.View(), "Auto text policy cap: 64 KiB") || calls.Load() != 1 || configReads.Load() != 1 || pauses.Load() != 0 {
		t.Fatal("policy cap unreachable or scrolling made requests")
	}
	wide, _ := small.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	assertViewport(wide, 120, 40)
	if !strings.Contains(wide.View(), "Policy: enabled") || !strings.Contains(wide.View(), "Auto text policy cap: 64 KiB") {
		t.Fatal("resize lost rows")
	}
	width, _ := ready.Update(tea.WindowSizeMsg{Width: 10, Height: 8})
	assertViewport(width, 10, 8)
	if _, cmd := width.Update(key('p')); cmd != nil {
		t.Fatal("blind pause on tiny terminal")
	}
	tiny, _ := ready.Update(tea.WindowSizeMsg{Width: 48, Height: 1})
	assertViewport(tiny, 48, 1)
	if _, cmd := tiny.Update(key('p')); cmd != nil {
		t.Fatal("blind pause on one line")
	}
	wait, act := ready.Update(key('p'))
	if act == nil {
		t.Fatal("pause not offered")
	}
	if _, again := wait.Update(key('p')); again != nil {
		t.Fatal("duplicate pause while waiting")
	}
	done, _ := wait.Update(act())
	if pauses.Load() != 1 || configReads.Load() != 1 || !strings.Contains(done.View(), "Policy: paused") ||
		!strings.Contains(done.View(), "Local PNG setting: 1 MiB") ||
		!strings.Contains(done.View(), "Saved auto formats:\nImages: on\nHTML: off\nFile references: on") {
		t.Fatal(done.View())
	}
	if _, cmd := done.Update(key('p')); cmd != nil {
		t.Fatal("offered a second pause")
	}
	back, _ := done.Update(tea.KeyMsg{Type: tea.KeyEsc})
	stale, _ := back.Update(reply)
	if stale.(screen).mode != "" || stale.(screen).title != "Overview" {
		t.Fatal("stale reply reopened policy")
	}
}

func TestClipboardPolicyWithoutDaemonIsInert(t *testing.T) {
	m := screen{ctx: context.Background(), state: t.TempDir()}
	open, load := m.loadClipboardPolicy(false)
	ready, _ := open.Update(load())
	if !strings.Contains(ready.View(), "Clipboard policy unavailable.") {
		t.Fatal(ready.View())
	}
	if _, cmd := ready.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}}); cmd != nil {
		t.Fatal("failed read allowed pause")
	}
}

func TestClipboardPolicyKeepsStatusWhenConfigCannotSupplyLimit(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		code    int
		body    string
		limit   string
		formats string
	}{
		{"older_daemon_route_missing", 404, "private error", "", "Saved auto formats unavailable."},
		{"older_daemon_clipboard_missing", 200, `{}`, "", "Saved auto formats unavailable."},
		{"stale_out_of_bounds", 200, `{"clipboard":{"max_payload_bytes":8388609}}`, "", "Saved auto formats unavailable."},
		{"malformed", 200, `{"clipboard":{"max_payload_bytes":"private value","sync_html":false}}`, "", "Saved auto formats:\nImages: unavailable\nHTML: off\nFile references: unavailable"},
		{"configured_below_text_protocol_cap", 200, `{"clipboard":{"max_payload_bytes":1000,"sync_images":"private malformed","sync_html":null,"sync_file_refs":false}}`, "1000 bytes", "Saved auto formats:\nImages: unavailable\nHTML: unavailable\nFile references: off"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("unexpected authorization")
				}
				switch r.Method + " " + r.URL.RequestURI() {
				case "POST /v1/clipboard/auto":
					_, _ = fmt.Fprint(w, `{"auto_sync":false,"paused":false,"target_eligible":false,"runtime":"not_implemented"}`)
				case "GET /v1/config":
					w.WriteHeader(fixture.code)
					_, _ = fmt.Fprint(w, fixture.body)
				default:
					t.Error("policy view requested unexpected content or mutation")
					http.NotFound(w, r)
				}
			}))
			defer s.Close()
			state := t.TempDir()
			for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			m := screen{ctx: context.Background(), state: state}
			busy, load := m.loadClipboardPolicy(false)
			ready, _ := busy.Update(load())
			view := ready.View()
			if !strings.Contains(view, "Policy: off") || !strings.Contains(view, "PNG: protocol max 8 MiB") || strings.Contains(view, "private") {
				t.Fatalf("status/manual protocol values lost: %q", view)
			}
			if !strings.Contains(view, fixture.formats) {
				t.Fatalf("unexpected saved formats: %q", view)
			}
			if fixture.limit == "" {
				if !strings.Contains(view, "Local size setting unavailable.") || strings.Contains(view, "Auto text policy cap:") {
					t.Fatalf("unavailable config advertised a guessed limit: %q", view)
				}
			} else if !strings.Contains(view, "Local PNG setting: "+fixture.limit) || !strings.Contains(view, "Auto text policy cap: "+fixture.limit) {
				t.Fatalf("effective local cap not displayed: %q", view)
			}
		})
	}
}
