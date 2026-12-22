package tui

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestNetworksViewReadsStatusAndConfiguredPeers(t *testing.T) {
	state := t.TempDir()
	requests := make(chan string, 4)
	pin := strings.Repeat("a", 64)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		select {
		case requests <- r.URL.Path:
		default:
			t.Error("unexpected additional request")
		}
		switch r.URL.Path {
		case "/v1/status":
			fmt.Fprintf(w, `{"name":"local","address":"127.0.0.1:3000","fingerprint":"%s","token":"never display"}`, pin)
		case "/v1/networks/outbound-policy":
			fmt.Fprint(w, `{"active":false,"allow_cidrs":[],"block_cidrs":[]}`)
		case "/v1/peers":
			fmt.Fprintf(w, `[{"name":"phone\n\u001b[31m","address":"192.168.1.2:3000","endpoints":["[fd00::1]:3000"],"fingerprint":"%s"}]`, pin)
		case "/v1/networks/reachability":
			fmt.Fprintf(w, `[{"peer":"phone\n\u001b[31m","fingerprint":"%s","status":"unknown","stale":true,"observed_at":"2026-12-22T10:00:00Z","last_seen":"2026-12-22T10:00:00Z","routes":[{"endpoint":"192.168.1.2:3000","status":"reachable","observed_at":"2026-12-22T10:00:00Z","latency_ms":1},{"endpoint":"[fd00::1]:3000","status":"offline","observed_at":"2026-12-22T10:00:00Z"}]}]`, pin)
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	for file, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "test-token"} {
		if err := os.WriteFile(filepath.Join(state, file), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	overview := screen{ctx: context.Background(), state: state, title: "Overview", width: 100}
	if !strings.Contains(overview.View(), "n Networks") {
		t.Fatal("overview does not show networks shortcut")
	}
	next, cmd := overview.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if cmd == nil || next.(screen).title != networkTitle {
		t.Fatal("n did not open the networks view")
	}
	result := cmd()
	next, _ = next.Update(result)
	m := next.(screen)
	for _, want := range []string{
		"reachable via local control", "127.0.0.1:3000", "loopback", pin,
		"Local interfaces", "Discovery and reachability not checked",
		"trusted configuration", "[fd00::1]:3000", "Cached reachability observations", "Stale; current reachability unknown", "Last authenticated seen", `phone\n\x1b[31m`,
	} {
		if !strings.Contains(m.body, want) {
			t.Errorf("missing %q from report:\n%s", want, m.body)
		}
	}
	for _, forbidden := range []string{"never display", "test-token", "\x1b"} {
		if strings.Contains(m.body, forbidden) {
			t.Errorf("unsafe text %q in report", forbidden)
		}
	}
	close(requests)
	var routes []string
	for route := range requests {
		routes = append(routes, route)
	}
	if !slices.Equal(routes, []string{"/v1/status", "/v1/networks/outbound-policy", "/v1/peers", "/v1/networks/reachability"}) {
		t.Fatalf("unexpected routes: %v", routes)
	}

	next, _ = m.Update(tea.WindowSizeMsg{Width: 18, Height: 8})
	narrow := next.(screen)
	for _, line := range strings.Split(narrow.View(), "\n") {
		if len(line) > 18 {
			t.Errorf("line exceeds terminal width: %q", line)
		}
	}
	if !strings.Contains(strings.Join(narrow.scrollLines(), ""), pin) {
		t.Fatal("narrow layout discarded the fingerprint")
	}
	next, _ = narrow.Update(tea.KeyMsg{Type: tea.KeyDown})
	if next.(screen).page != 1 {
		t.Fatal("could not scroll network report")
	}

	next, action := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if action != nil || next.(screen).title != "Overview" {
		t.Fatal("Esc should go back without quitting")
	}
	next, _ = next.Update(result)
	if next.(screen).title != "Overview" {
		t.Fatal("stale networks reply replaced a newer view")
	}
}

func TestNetworksWithoutDaemonInTerminalAndFallback(t *testing.T) {
	state := t.TempDir()
	m := screen{ctx: context.Background(), state: state}
	next, cmd := m.loadNetworks()
	updated, _ := next.Update(cmd())
	body := updated.(screen).body
	if !strings.Contains(body, "Daemon: unavailable") || !strings.Contains(body, "Local interfaces") {
		t.Fatalf("missing offline diagnostics: %s", body)
	}
	var output bytes.Buffer
	if err := Run(m.ctx, state, strings.NewReader("n\nx\n"), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "n networks") || !strings.Contains(output.String(), "Daemon: unavailable") {
		t.Fatalf("fallback did not show networks: %s", output.String())
	}
}
