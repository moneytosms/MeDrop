package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestClipboardPolicyReviewedResumeExactAndExplicit(t *testing.T) {
	pin := strings.Repeat("a", 32) + strings.Repeat("b", 32)
	peer := "saved peer\x1b[2J"
	var writes atomic.Int32
	var legacy atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		if r.Method != http.MethodPost || r.URL.RequestURI() != "/v1/clipboard/auto" || r.Header.Get("Authorization") != "Bearer fixture" ||
			json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 3 || q["action"] != "resume-reviewed" || q["peer"] != peer || q["fingerprint"] != pin {
			t.Error("unexpected mutation, unpinned resume or legacy fallback")
			http.Error(w, "private response", 400)
			return
		}
		writes.Add(1)
		if legacy.Load() {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"auto_sync": true, "paused": false, "peer": peer, "fingerprint": pin, "target_eligible": true, "runtime": "not_implemented",
		})
	}))
	defer h.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	truth := true
	saved := &clipboardPolicyStatus{Enabled: &truth, Paused: &truth, Eligible: &truth, Peer: peer, Fingerprint: pin, Runtime: "not_implemented"}
	var m tea.Model
	reset := func(s *clipboardPolicyStatus) {
		m = screen{ctx: t.Context(), state: state, mode: clipboardPolicyMode, title: clipboardPolicyMode, width: 42, height: 20, clipboardPolicy: clipboardPolicyViewState{status: s}}
	}
	key := func(v string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(v), Paste: paste}
	}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	for _, broken := range []*clipboardPolicyStatus{{}, {Enabled: &truth, Paused: &truth, Eligible: &truth, Peer: peer, Fingerprint: "bad"}} {
		reset(broken)
		if step(key("u", false)) != nil || m.(screen).clipboardPolicy.resume != nil {
			t.Fatal("unreviewable target opened a mutation approval")
		}
	}
	reset(saved)
	if strings.Contains(m.View(), pin) || step(key("u", true)) != nil || m.(screen).clipboardPolicy.resume != nil {
		t.Fatal("pin leaked or paste opened review")
	}
	if step(key("u", false)) != nil || writes.Load() != 0 {
		t.Fatal("opening review mutated policy")
	}
	rows := m.View()
	visiblePin := strings.ReplaceAll(strings.SplitN(rows, "Fingerprint: ", 2)[1], "\n", "")
	if !strings.HasPrefix(visiblePin, pin) || !strings.Contains(rows, `\x1b`) || strings.Contains(rows, "\x1b") || !strings.Contains(rows, "Native watcher remains unavailable.") {
		t.Fatal(rows)
	}
	step(key("n", false))
	if m.(screen).clipboardPolicy.resume != nil || step(key("y", false)) != nil {
		t.Fatal("cancel left approval actionable")
	}
	step(key("u", false))
	step(tea.WindowSizeMsg{Width: 38, Height: 9})
	if step(key("y", false)) != nil {
		t.Fatal("tiny review accepted")
	}
	step(tea.WindowSizeMsg{Width: 42, Height: 1})
	if strings.Count(strings.TrimSuffix(m.View(), "\n"), "\n") != 0 || step(key("y", false)) != nil {
		t.Fatal("one-line resume viewport overflow or blind confirmation")
	}
	step(tea.WindowSizeMsg{Width: 42, Height: 20})
	if m.(screen).clipboardPolicy.resume == nil || m.(screen).clipboardPolicy.resume.fingerprint != pin {
		t.Fatal("resize lost reviewed target")
	}
	if step(key("y", true)) != nil {
		t.Fatal("pasted y accepted")
	}
	do := step(key("y", false))
	if do == nil || step(key("y", false)) != nil {
		t.Fatal("expected one resume request")
	}
	step(do())
	if writes.Load() != 1 || !strings.Contains(m.View(), "Native watcher unavailable.") || *m.(screen).clipboardPolicy.status.Paused {
		t.Fatal(m.View())
	}
	reset(saved)
	legacy.Store(true)
	step(key("u", false))
	step(step(key("y", false))())
	if writes.Load() != 2 || !strings.Contains(m.View(), "Saved resume not confirmed") {
		t.Fatal("old daemon triggered a fallback or false success")
	}
	reset(saved)
	step(key("u", false))
	late := step(key("y", false))()
	step(tea.KeyMsg{Type: tea.KeyEsc})
	step(late)
	if m.(screen).mode != "" || strings.Contains(m.View(), "Saved resume not confirmed") {
		t.Fatal("late result revived dismissed review")
	}
}
