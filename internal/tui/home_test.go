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
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type recordedRequest struct {
	Method string
	Path   string
	Body   map[string]any
}

type fakeHomeServer struct {
	server   *httptest.Server
	state    string
	mu       sync.Mutex
	view     homeView
	requests []recordedRequest
	unknown  []string
}

func newFakeHomeServer(t *testing.T, view homeView) *fakeHomeServer {
	t.Helper()
	f := &fakeHomeServer{view: view}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		var body map[string]any
		if r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		f.requests = append(f.requests, recordedRequest{Method: r.Method, Path: r.URL.Path, Body: body})
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/home":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(f.view)
		case "POST /v1/listening",
			"POST /v1/visibility",
			"POST /v1/pair/nearby/start",
			"POST /v1/pair/nearby/confirm",
			"POST /v1/pair/nearby/cancel",
			"POST /v1/incoming/decision",
			"POST /v1/self/name",
			"POST /v1/peers/label",
			"POST /v1/inbox/dismiss",
			"POST /v1/inbox/restore",
			"POST /v1/inbox/clear",
			"POST /v1/sync/answer",
			"POST /v1/send":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			f.unknown = append(f.unknown, r.Method+" "+r.URL.Path)
			http.Error(w, "unknown route", http.StatusNotFound)
		}
	}))
	t.Cleanup(f.server.Close)
	state := t.TempDir()
	addr := strings.TrimPrefix(f.server.URL, "http://")
	if err := os.WriteFile(filepath.Join(state, "control.addr"), []byte(addr), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "control.token"), []byte("test-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.state = state
	return f
}

func (f *fakeHomeServer) lastRequest() recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return recordedRequest{}
	}
	return f.requests[len(f.requests)-1]
}

func (f *fakeHomeServer) all() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedRequest(nil), f.requests...)
}

func (f *fakeHomeServer) assertNoUnknown(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.unknown) > 0 {
		t.Fatalf("unexpected unknown endpoints called: %v", f.unknown)
	}
}

func testHomeView() homeView {
	return homeView{
		Revision:  "rev-1",
		Self:      homeSelf{Name: "Desk", Fingerprint: strings.Repeat("0", 64)},
		Listening: homeListening{Asked: true, On: true, Reachable: true},
	}
}

func execAction(t *testing.T, m homeModel, cmd tea.Cmd) homeModel {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected command, got nil")
	}
	msg := cmd()
	next, _ := m.Update(msg)
	return next.(homeModel)
}

// execBatchActions runs a command the way Bubble Tea would. Batches run in order,
// and a member still running after 300ms (an undo timer) is left alone.
func execBatchActions(t *testing.T, m homeModel, cmd tea.Cmd) homeModel {
	t.Helper()
	if cmd == nil {
		return m
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		next, _ := m.Update(msg)
		return next.(homeModel)
	}
	for _, c := range batch {
		if c == nil {
			continue
		}
		done := make(chan tea.Msg, 1)
		go func(c tea.Cmd) { done <- c() }(c)
		select {
		case msg := <-done:
			next, _ := m.Update(msg)
			m = next.(homeModel)
		case <-time.After(300 * time.Millisecond):
		}
	}
	return m
}

func runeKey(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func assertHomeFits(t *testing.T, view string, width, height int) {
	t.Helper()
	rows := strings.Split(view, "\n")
	if len(rows) > height {
		t.Fatalf("height %d > %d:\n%s", len(rows), height, view)
	}
	for i, row := range rows {
		plain := cleanText(row)
		if w := displayWidth(plain); w > width {
			t.Fatalf("row %d width %d > %d: %q", i+1, w, width, plain)
		}
	}
}

func TestHomeEndpointsMatchEngine(t *testing.T) {
	srv := newFakeHomeServer(t, testHomeView())
	now := time.Unix(1000, 0)
	m := newHomeModel(context.Background(), srv.state, false)
	m.now = func() time.Time { return now }

	// Poll /v1/home.
	msg := m.Init()()
	updated, _ := m.Update(msg)
	m = updated.(homeModel)
	if got := srv.lastRequest(); got.Method != "GET" || got.Path != "/v1/home" {
		t.Fatalf("expected GET /v1/home, got %+v", got)
	}

	// First run -> POST /v1/visibility.
	firstRun := testHomeView()
	firstRun.Listening = homeListening{Asked: false, On: false, Reachable: true}
	m.applyView(firstRun)
	updated, cmd := m.Update(runeKey('y'))
	m = execAction(t, updated.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/visibility" || got.Body["mode"] != "everyone" {
		t.Fatalf("unexpected first-run request: %+v", got)
	}

	// Off shows quiet line and r turns visibility back on -> POST /v1/visibility.
	offView := testHomeView()
	offView.Visibility = "off"
	offView.Listening = homeListening{Asked: true, On: false, Reachable: true}
	m.applyView(offView)
	if !strings.Contains(m.View(), "Off") || !strings.Contains(m.View(), "r Turn on") {
		t.Fatalf("expected quiet Off line, got:\n%s", m.View())
	}
	updated, cmd = m.Update(runeKey('r'))
	m = execAction(t, updated.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/visibility" || got.Body["mode"] != "everyone" {
		t.Fatalf("unexpected turn-on request: %+v", got)
	}

	// Nearby start -> POST /v1/pair/nearby/start.
	withNearby := testHomeView()
	withNearby.Nearby = []homeNearby{{Name: "Phone", Address: "127.0.0.1:47101"}}
	m.applyView(withNearby)
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = execAction(t, updated.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/pair/nearby/start" || got.Body["name"] != "Phone" || got.Body["address"] != "127.0.0.1:47101" {
		t.Fatalf("unexpected pair start request: %+v", got)
	}

	// Pairing confirm mine -> POST /v1/pair/nearby/confirm mode=automatic.
	withPair := testHomeView()
	withPair.Pairing = &homePairing{ID: "pair-1", Name: "Phone", Code: "482917", State: "compare"}
	m.applyView(withPair)
	now = now.Add(600 * time.Millisecond)
	updated, cmd = m.Update(runeKey('m'))
	m = execAction(t, updated.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/pair/nearby/confirm" || got.Body["id"] != "pair-1" || got.Body["mode"] != "automatic" {
		t.Fatalf("unexpected pair confirm (mine) request: %+v", got)
	}

	// Pairing confirm someone else -> mode=manual.
	withPair2 := testHomeView()
	withPair2.Pairing = &homePairing{ID: "pair-2", Name: "Guest", Code: "123456", State: "compare"}
	m.applyView(withPair2)
	now = now.Add(600 * time.Millisecond)
	updated, cmd = m.Update(runeKey('s'))
	m = execAction(t, updated.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/pair/nearby/confirm" || got.Body["id"] != "pair-2" || got.Body["mode"] != "manual" {
		t.Fatalf("unexpected pair confirm (someone else) request: %+v", got)
	}

	// Pairing cancel -> POST /v1/pair/nearby/cancel.
	withPair3 := testHomeView()
	withPair3.Pairing = &homePairing{ID: "pair-3", Name: "Guest", Code: "654321", State: "compare"}
	m.applyView(withPair3)
	now = now.Add(600 * time.Millisecond)
	updated, cmd = m.Update(runeKey('n'))
	m = execAction(t, updated.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/pair/nearby/cancel" || got.Body["id"] != "pair-3" {
		t.Fatalf("unexpected pair cancel request: %+v", got)
	}

	// Incoming accept & decline -> POST /v1/incoming/decision.
	withIncoming := testHomeView()
	withIncoming.Incoming = []homeIncoming{{ID: "inc-1", Peer: "Pontus", Name: "notes.txt", Kind: "file", Files: 12, Bytes: 48_000_000}}
	m.applyView(withIncoming)
	now = now.Add(600 * time.Millisecond)
	updated, cmd = m.Update(runeKey('a'))
	m = execAction(t, updated.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/incoming/decision" || got.Body["id"] != "inc-1" || got.Body["action"] != "approve" {
		t.Fatalf("unexpected incoming approve request: %+v", got)
	}

	withIncoming.Incoming = []homeIncoming{{ID: "inc-2", Peer: "Pontus", Name: "notes.txt", Kind: "file", Size: 1024}}
	m.applyView(withIncoming)
	now = now.Add(600 * time.Millisecond)
	updated, cmd = m.Update(runeKey('d'))
	m = execAction(t, updated.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/incoming/decision" || got.Body["id"] != "inc-2" || got.Body["action"] != "decline" {
		t.Fatalf("unexpected incoming decline request: %+v", got)
	}

	srv.assertNoUnknown(t)
}

func TestHomeSameNameTargetsTypedIdentityAndMatchesFingerprint(t *testing.T) {
	pairedPin := strings.Repeat("a", 64)
	view := testHomeView()
	view.People = []homePeer{
		{Name: "Pontus", Fingerprint: pairedPin, Mine: false, Presence: "away"},
	}
	view.Nearby = []homeNearby{
		{Name: "Pontus", Address: "192.168.1.99:47101"},
	}
	// Sending job belongs to a DIFFERENT fingerprint that also claims name "Pontus".
	view.Sending = []homeSend{
		{ID: "spoof", Peer: "Pontus", Fingerprint: strings.Repeat("b", 64), Kind: "file", Name: "x", Files: 1, Bytes: 100, Sent: 50, State: "sending"},
	}
	srv := newFakeHomeServer(t, view)
	m := newHomeModel(context.Background(), srv.state, false)
	m.hasView = true
	m.applyView(view)

	// Status on paired Pontus must NOT reflect spoofed fingerprint's sending job.
	rendered := m.View()
	if strings.Contains(rendered, "50%") {
		t.Fatalf("matched sending job by name instead of fingerprint:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Away") {
		t.Fatalf("expected Away status on away paired device:\n%s", rendered)
	}

	// Cursor starts on paired Pontus (not heading, not nearby). Sending text must target pairedPin.
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(homeModel)
	if m.prompt != promptSendMenu || m.targetPeer.Fingerprint != pairedPin {
		t.Fatalf("expected paired Pontus send menu, got prompt=%d peer=%+v", m.prompt, m.targetPeer)
	}
	updated, _ = m.Update(runeKey('t'))
	m = updated.(homeModel)
	for _, r := range "hello" {
		updated, _ = m.Update(runeKey(r))
		m = updated.(homeModel)
	}
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = execAction(t, updated.(homeModel), cmd)
	got := srv.lastRequest()
	if got.Path != "/v1/send" || got.Body["target_fingerprint"] != pairedPin || got.Body["peer"] != "Pontus" || got.Body["text"] != "hello" {
		t.Fatalf("expected pinned send to paired Pontus, got %+v", got)
	}
	// Returning home after send completes.
	if m.prompt != promptNone {
		t.Fatalf("expected send completion to return home, got prompt=%d", m.prompt)
	}

	// Moving down skips the "Nearby" heading and lands on nearby Pontus.
	updated, _ = m.Update(runeKey('j'))
	m = updated.(homeModel)
	row, ok := m.selectedRow()
	if !ok || row.kind != rowNearby || row.nearby.Address != "192.168.1.99:47101" {
		t.Fatalf("expected nearby Pontus row, got %+v (ok=%v)", row, ok)
	}
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = execAction(t, updated.(homeModel), cmd)
	got = srv.lastRequest()
	if got.Path != "/v1/pair/nearby/start" || got.Body["address"] != "192.168.1.99:47101" {
		t.Fatalf("expected pair start for nearby Pontus, got %+v", got)
	}
	srv.assertNoUnknown(t)
}

func TestHomePollErrorBackoffAndRecovery(t *testing.T) {
	m := newHomeModel(context.Background(), t.TempDir(), false)
	next, cmd := m.Update(homePollMsg{seq: 0, err: fmt.Errorf("dial failed")})
	m = next.(homeModel)
	if !m.down || !strings.Contains(m.pollErr, "share daemon start") {
		t.Fatalf("expected down notice with start command, got down=%v err=%q", m.down, m.pollErr)
	}
	if cmd == nil {
		t.Fatal("expected delayed retry command")
	}
	// Ensure command does NOT immediately return homePollMsg (it waits 2s).
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		t.Fatalf("poll retried immediately without backoff: %T", msg)
	case <-time.After(100 * time.Millisecond):
	}
	view := m.View()
	if !strings.Contains(view, "share daemon start") {
		t.Fatalf("down view missing hint:\n%s", view)
	}

	// Recovery clears the notice.
	next, _ = m.Update(homePollMsg{seq: m.pollSeq, view: testHomeView()})
	m = next.(homeModel)
	if m.down || m.pollErr != "" {
		t.Fatalf("recovery did not clear notice: down=%v err=%q", m.down, m.pollErr)
	}
}

func TestHomeSelectionSkipsHeadingsAndPreservesIdentity(t *testing.T) {
	pinA := strings.Repeat("1", 64)
	pinB := strings.Repeat("2", 64)
	pinC := strings.Repeat("3", 64)
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true

	v1 := testHomeView()
	v1.People = []homePeer{
		{Name: "Alice", Fingerprint: pinA, Mine: true},
		{Name: "Bob", Fingerprint: pinB, Mine: false},
	}
	m.applyView(v1)
	row, ok := m.selectedRow()
	if !ok || row.peer.Fingerprint != pinA {
		t.Fatalf("expected initial selection on Alice, got %+v", row)
	}

	// Move down: must skip "People" heading and select Bob.
	next, _ := m.Update(runeKey('j'))
	m = next.(homeModel)
	row, ok = m.selectedRow()
	if !ok || row.peer.Fingerprint != pinB {
		t.Fatalf("expected selection on Bob, got %+v", row)
	}

	// New view inserts Carol ahead of Bob; Bob must stay selected by identity.
	v2 := testHomeView()
	v2.People = []homePeer{
		{Name: "Alice", Fingerprint: pinA, Mine: true},
		{Name: "Carol", Fingerprint: pinC, Mine: true},
		{Name: "Bob", Fingerprint: pinB, Mine: false},
	}
	m.applyView(v2)
	row, ok = m.selectedRow()
	if !ok || row.peer.Fingerprint != pinB {
		t.Fatalf("selection drifted when rows moved: %+v", row)
	}
}

func TestHomeEmptyGroupsHiddenAndEmptyState(t *testing.T) {
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true
	m.applyView(testHomeView())
	view := m.View()
	for _, forbidden := range []string{"My devices", "People", "Nearby", "Received"} {
		if strings.Contains(view, forbidden) {
			t.Fatalf("empty group heading %q should be hidden:\n%s", forbidden, view)
		}
	}
	if !strings.Contains(view, "No devices yet") {
		t.Fatalf("expected empty state message:\n%s", view)
	}

	// Only Nearby populated: other headings stay hidden.
	v := testHomeView()
	v.Nearby = []homeNearby{{Name: "Tablet", Address: "192.168.1.5:47101"}}
	m.applyView(v)
	view = m.View()
	if !strings.Contains(view, "Nearby") {
		t.Fatalf("expected Nearby heading:\n%s", view)
	}
	for _, forbidden := range []string{"My devices", "People", "Received"} {
		if strings.Contains(view, forbidden) {
			t.Fatalf("empty group heading %q should be hidden:\n%s", forbidden, view)
		}
	}
}

func TestHomePromptsCaptureKeysAndGuard500ms(t *testing.T) {
	now := time.Unix(2000, 0)
	v := testHomeView()
	v.People = []homePeer{{Name: "Alice", Fingerprint: strings.Repeat("a", 64), Mine: true}}
	v.Incoming = []homeIncoming{{ID: "inc-1", Peer: "Pontus", Kind: "file", Files: 12, Bytes: 48_000_000}}
	srv := newFakeHomeServer(t, v)
	m := newHomeModel(context.Background(), srv.state, false)
	m.now = func() time.Time { return now }
	m.hasView = true
	m.applyView(v)

	rendered := m.View()
	if !strings.Contains(rendered, "Pontus wants to send 12 files, 48 MB") {
		t.Fatalf("incoming description missing:\n%s", rendered)
	}

	// List must not move underneath, Enter must never accept, and a/d within 500ms must be ignored.
	for _, k := range []tea.KeyMsg{
		runeKey('j'),
		runeKey('a'),
		runeKey('d'),
		{Type: tea.KeyEnter},
	} {
		next, cmd := m.Update(k)
		m = next.(homeModel)
		if cmd != nil {
			t.Fatalf("key %q triggered action during guard/modal", k.String())
		}
	}

	// When incoming request ID changes, the 500ms guard resets for the new ID.
	now = now.Add(600 * time.Millisecond)
	v2 := v
	v2.Incoming = []homeIncoming{{ID: "inc-2", Peer: "Other", Kind: "file", Name: "secret.pdf", Size: 2048}}
	m.applyView(v2)
	next, cmd := m.Update(runeKey('a'))
	m = next.(homeModel)
	if cmd != nil {
		t.Fatal("accepted newly changed incoming request before 500ms guard")
	}
	now = now.Add(600 * time.Millisecond)
	// Enter still never accepts after guard elapses.
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(homeModel)
	if cmd != nil {
		t.Fatal("Enter accepted incoming request")
	}
	// Accept applies to the currently shown ID (inc-2).
	next, cmd = m.Update(runeKey('a'))
	m = execAction(t, next.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/incoming/decision" || got.Body["id"] != "inc-2" || got.Body["action"] != "approve" {
		t.Fatalf("expected approve for inc-2, got %+v", got)
	}

	// Pairing prompt guard and Enter never confirms.
	vp := testHomeView()
	vp.Pairing = &homePairing{ID: "pair-9", Name: "Tablet", Code: "482917", State: "compare"}
	m.applyView(vp)
	pView := m.View()
	if !strings.Contains(pView, "Same code on both?") || !strings.Contains(pView, "mine") || !strings.Contains(pView, "someone else's") {
		t.Fatalf("pairing prompt missing required copy:\n%s", pView)
	}
	for _, k := range []tea.KeyMsg{runeKey('m'), runeKey('s'), runeKey('n'), {Type: tea.KeyEnter}} {
		next, cmd = m.Update(k)
		m = next.(homeModel)
		if cmd != nil {
			t.Fatalf("pairing key %q acted before 500ms guard", k.String())
		}
	}
	now = now.Add(600 * time.Millisecond)
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(homeModel)
	if cmd != nil {
		t.Fatal("Enter confirmed pairing")
	}
	srv.assertNoUnknown(t)
}

func TestHomeProgressBarAndStatuses(t *testing.T) {
	pins := [5]string{
		strings.Repeat("1", 64),
		strings.Repeat("2", 64),
		strings.Repeat("3", 64),
		strings.Repeat("4", 64),
		strings.Repeat("5", 64),
	}
	v := testHomeView()
	v.People = []homePeer{
		{Name: "Streaming", Fingerprint: pins[0], Mine: true},
		{Name: "Done", Fingerprint: pins[1], Mine: true},
		{Name: "Failed", Fingerprint: pins[2], Mine: false},
		{Name: "Declined", Fingerprint: pins[3], Mine: false},
		{Name: "Paused", Fingerprint: pins[4], Mine: false},
	}
	v.Sending = []homeSend{
		{ID: "s1", Fingerprint: pins[0], Bytes: 100, Sent: 100, State: "sending"},
		{ID: "s2", Fingerprint: pins[1], Bytes: 100, Sent: 100, State: "done", Skipped: 2},
		{ID: "s3", Fingerprint: pins[2], Bytes: 100, Sent: 0, State: "failed", Error: "boom"},
		{ID: "s4", Fingerprint: pins[3], Bytes: 100, Sent: 0, State: "declined"},
		{ID: "s5", Fingerprint: pins[4], Bytes: 100, Sent: 50, State: "paused"},
	}

	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true
	m.applyView(v)
	view := m.View()

	// Sending at 100% bytes streamed must NOT close/fill the bar yet.
	if !strings.Contains(view, "█████████░") || !strings.Contains(view, "97%") {
		t.Fatalf("expected unclosed bar while state=sending:\n%s", view)
	}
	// Done MUST fill the bar completely and show skipped count.
	if !strings.Contains(view, "██████████") || !strings.Contains(view, "Sent, 2 skipped") {
		t.Fatalf("expected full bar and 'Sent, 2 skipped':\n%s", view)
	}
	for _, want := range []string{"Did not send", "Declined", "Paused"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected status %q:\n%s", want, view)
		}
	}
}

func TestHomeSanitizesUntrustedStringsAndHonorsNoColor(t *testing.T) {
	v := testHomeView()
	v.Self.Name = "My\x1b[31mMac\x1b]0;spoof\x07\u202e"
	v.People = []homePeer{
		{Name: "Alice\x1b[2J\n\r\t\u202e", Fingerprint: strings.Repeat("a", 64), Mine: true},
	}
	v.Received = []homeReceived{
		{TransferKey: "k-0", Name: "doc\x1b[31m.pdf", Sender: "Bob\x1b[0m", Kind: "file", Size: 500},
	}

	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true
	m.applyView(v)
	view := m.View()
	if strings.Contains(view, "\x1b") || strings.Contains(view, "\x07") || strings.Contains(view, "\u202e") || strings.Contains(view, "[31m") || strings.Contains(view, "[2J") {
		t.Fatalf("escape or control leaked (or color emitted with NO_COLOR):\n%q", view)
	}
	if !strings.Contains(view, "Alice") || !strings.Contains(view, "doc.pdf") {
		t.Fatalf("cleaned names missing:\n%s", view)
	}

	// With color enabled, accent escapes appear cleanly.
	mc := newHomeModel(context.Background(), t.TempDir(), true)
	mc.hasView = true
	mc.applyView(v)
	if !strings.Contains(mc.View(), "\x1b[1;34m") {
		t.Fatalf("expected existing accent style when color is enabled")
	}
}

func TestHomeViewport50DevicesAndSmallScreens(t *testing.T) {
	v := testHomeView()
	for i := 0; i < 50; i++ {
		name := fmt.Sprintf("Device %02d 東京", i)
		v.People = append(v.People, homePeer{
			Name:        name,
			Fingerprint: fmt.Sprintf("%064x", i+1),
			Mine:        i < 10,
			Presence:    "ready",
		})
	}
	v.People[25].Name = "LongName " + strings.Repeat("日本語", 20)

	for _, sz := range []struct{ w, h int }{{80, 24}, {40, 20}} {
		m := newHomeModel(context.Background(), t.TempDir(), false)
		m.width, m.height = sz.w, sz.h
		m.hasView = true
		m.applyView(v)

		// Scroll all the way to the 50th device.
		for i := 0; i < 55; i++ {
			view := m.View()
			assertHomeFits(t, view, sz.w, sz.h)
			if !strings.Contains(view, "> ") {
				t.Fatalf("selected row scrolled out of view at %dx%d step %d:\n%s", sz.w, sz.h, i, view)
			}
			if !strings.Contains(view, "Quit") {
				t.Fatalf("footer missing at %dx%d:\n%s", sz.w, sz.h, view)
			}
			next, _ := m.Update(runeKey('j'))
			m = next.(homeModel)
		}

		// Check pairing prompt fits at both sizes.
		vp := testHomeView()
		vp.Pairing = &homePairing{ID: "p", Name: "Phone", Code: "482917", State: "compare"}
		m.applyView(vp)
		assertHomeFits(t, m.View(), sz.w, sz.h)

		// Check incoming prompt fits at both sizes.
		vi := testHomeView()
		vi.Incoming = []homeIncoming{{ID: "i", Peer: "Pontus", Kind: "file", Files: 12, Bytes: 48_000_000}}
		m.applyView(vi)
		assertHomeFits(t, m.View(), sz.w, sz.h)
	}
}

func TestHomeAdvancedEscAndQReturnHome(t *testing.T) {
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true
	m.applyView(testHomeView())

	for _, back := range []tea.KeyMsg{{Type: tea.KeyEsc}, runeKey('q')} {
		next, _ := m.Update(runeKey('A'))
		m = next.(homeModel)
		if m.advanced == nil || !strings.Contains(m.View(), "Overview") {
			t.Fatalf("did not enter Advanced view: %s", m.View())
		}
		next, _ = m.Update(back)
		m = next.(homeModel)
		if m.advanced != nil {
			t.Fatalf("key %q in Advanced Overview did not return home", back.String())
		}
	}
}

func TestHomeFilesTabCompletionAndCancelReturnsHome(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "report.pdf"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	v := testHomeView()
	v.People = []homePeer{{Name: "Alice", Fingerprint: strings.Repeat("a", 64), Mine: true}}
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true
	m.applyView(v)

	// Open send menu -> Files -> complete "rep" to report.pdf.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(homeModel)
	next, _ = m.Update(runeKey('f'))
	m = next.(homeModel)
	for _, r := range filepath.Join(dir, "rep") {
		next, _ = m.Update(runeKey(r))
		m = next.(homeModel)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = next.(homeModel)
	want := filepath.Join(dir, "report.pdf")
	if m.input != want {
		t.Fatalf("expected tab completion %q, got %q", want, m.input)
	}

	// Cancel Files prompt returns home.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(homeModel)
	if m.prompt != promptNone {
		t.Fatalf("expected Esc from Files to return home, got prompt=%d", m.prompt)
	}

	// Cancel Text prompt returns home.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(homeModel)
	next, _ = m.Update(runeKey('t'))
	m = next.(homeModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(homeModel)
	if m.prompt != promptNone {
		t.Fatalf("expected Esc from Text to return home, got prompt=%d", m.prompt)
	}
}

func TestHomeQuestionsWaitWhileTyping(t *testing.T) {
	now := time.Unix(1000, 0)
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.now = func() time.Time { return now }
	view := homeView{Revision: "1", Listening: homeListening{Asked: true, On: true}}
	m.hasView = true
	m.applyView(view)
	m.prompt = promptText
	view.Pairing = &homePairing{ID: "p", Name: "Stranger", Code: "123456", State: "compare", Incoming: true}
	view.Incoming = []homeIncoming{{ID: "i", Peer: "Asha", Name: "a.png", Kind: "file"}}
	m.applyView(view)
	now = now.Add(time.Minute)
	for _, key := range "madam" {
		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
		if m = next.(homeModel); cmd != nil {
			t.Fatalf("typing %q answered a question", key)
		}
	}
	if m.input != "madam" || !strings.Contains(m.View(), "Someone is asking") {
		t.Fatalf("typed %q, screen:\n%s", m.input, m.View())
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	next, cmd := next.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if cmd != nil || !strings.Contains(next.View(), "Same code on both?") {
		t.Fatalf("a stray key answered at once:\n%s", next.View())
	}
	now = now.Add(time.Second)
	if _, cmd = next.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}}); cmd == nil {
		t.Fatal("the question can no longer be answered")
	}
}

func TestHomeTerminalCancelFailureDoesNotTrapUser(t *testing.T) {
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true
	v := testHomeView()
	v.Pairing = &homePairing{ID: "p-done", Name: "Phone", State: "failed", Reason: "not reachable"}
	m.applyView(v)
	next, _ := m.Update(homeActionMsg{kind: "pair-cancel", id: "p-done", err: fmt.Errorf("daemon address: missing")})
	m = next.(homeModel)
	if m.activePairing() != nil {
		t.Fatal("user trapped in finished pairing screen after cancel error")
	}
	if strings.Contains(strings.ToLower(m.actionErr), "daemon") {
		t.Fatalf("raw jargon leaked into notice: %q", m.actionErr)
	}
}

func TestHomeReceivedFallbackTitleAndTotalSize(t *testing.T) {
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true
	v := testHomeView()
	v.Received = []homeReceived{
		{TransferKey: "abc-0", Name: "", Kind: "file", Size: 1000, Sender: "Alice", Path: "/a"},
		{TransferKey: "abc-1", Name: "", Kind: "file", Size: 2000, Sender: "Alice", Path: "/b"},
	}
	m.applyView(v)
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(homeModel)
	view := m.View()
	if !strings.Contains(view, "File") || !strings.Contains(view, "Files: 2") || !strings.Contains(view, "3 KB") {
		t.Fatalf("expected fallback title and total size 3 KB:\n%s", view)
	}
}

func TestHomeSmallTerminalsKeepOptionsAndInputVisible(t *testing.T) {
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true
	m.width, m.height = 27, 16
	m.actionErr = "Try again"
	v := testHomeView()
	v.Pairing = &homePairing{ID: "p", Name: "Phone", Code: "482913", State: "compare"}
	m.applyView(v)
	pairView := m.View()
	for _, want := range []string{"482 913", "m  Yes, it's mine", "n  No"} {
		if !strings.Contains(pairView, want) {
			t.Fatalf("missing %q on small pairing screen:\n%s", want, pairView)
		}
	}

	m2 := newHomeModel(context.Background(), t.TempDir(), false)
	m2.hasView = true
	m2.applyView(testHomeView())
	m2.width, m2.height = 40, 6
	m2.prompt = promptFiles
	m2.targetPeer = homePeer{Name: "Alice", Fingerprint: strings.Repeat("a", 64)}
	m2.input = "/tmp/hi.txt"
	if !strings.Contains(m2.View(), "> /tmp/hi.txt") {
		t.Fatalf("file input hidden on 40x6 screen:\n%s", m2.View())
	}
}

func TestHomeErrorTextSaysWhatHappened(t *testing.T) {
	for raw, want := range map[string]string{
		`Post "http://127.0.0.1:49821/v1/x": dial tcp 127.0.0.1:49821: connection refused`: "MeDrop is not running",
		"daemon address: file does not exist":                                              "MeDrop is not running",
		"daemon 409 Conflict: finish the current request":                                  "Finish the other request first",
		"daemon 500 Internal Server Error: disk":                                           "That didn't work",
		"peer foo not reachable":                                                           "That didn't work",
		"open /tmp/daemon peer dial.txt: no such file":                                     "open /tmp/daemon peer dial.txt: no such file",
	} {
		if got := homeErrorText(fmt.Errorf("%s", raw)); got != want {
			t.Errorf("homeErrorText(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestHomeShowsLabelAndFallsBackToName(t *testing.T) {
	v := testHomeView()
	v.People = []homePeer{
		{Name: "pontus-mac", Label: "Office Mac", Fingerprint: strings.Repeat("a", 64), Mine: true},
		{Name: "guest-pc", Label: "", Fingerprint: strings.Repeat("b", 64)},
	}
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true
	m.applyView(v)
	view := m.View()
	if !strings.Contains(view, "Office Mac") || strings.Contains(view, "pontus-mac") {
		t.Fatalf("labelled device should show its label only:\n%s", view)
	}
	if !strings.Contains(view, "guest-pc") {
		t.Fatalf("device without label should show its name:\n%s", view)
	}
}

func TestHomeRenameDeviceSendsLabel(t *testing.T) {
	fp := strings.Repeat("a", 64)
	v := testHomeView()
	v.People = []homePeer{{Name: "pontus-mac", Label: "Office Mac", Fingerprint: fp, Mine: true}}
	srv := newFakeHomeServer(t, v)
	m := newHomeModel(context.Background(), srv.state, false)
	m.hasView = true
	m.applyView(v)

	next, cmd := m.Update(runeKey('e'))
	m = next.(homeModel)
	if cmd != nil || m.prompt != promptRename || m.input != "Office Mac" {
		t.Fatalf("e should open rename with current label, got prompt=%d input=%q", m.prompt, m.input)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	m = next.(homeModel)
	for _, r := range "Den" {
		next, _ = m.Update(runeKey(r))
		m = next.(homeModel)
	}
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = execBatchActions(t, next.(homeModel), cmd)
	got := srv.lastRequest()
	if got.Path != "/v1/peers/label" || got.Body["peer"] != "pontus-mac" || got.Body["fingerprint"] != fp || got.Body["label"] != "Den" {
		t.Fatalf("unexpected label request: %+v", got)
	}

	// Saving the unchanged label is a no-op, and Esc cancels without a request.
	next, _ = m.Update(runeKey('e'))
	m = next.(homeModel)
	next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Fatal("unchanged label should not send a request")
	}
	m = next.(homeModel)
	next, _ = m.Update(runeKey('e'))
	next, _ = next.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if next.(homeModel).prompt != promptNone {
		t.Fatal("Esc should cancel rename")
	}

	// An empty name goes back to the device's own name.
	next, _ = m.Update(runeKey('e'))
	m = next.(homeModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	m = next.(homeModel)
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = execBatchActions(t, next.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/peers/label" || got.Body["label"] != "" {
		t.Fatalf("empty name should clear the label, got %+v", got)
	}
	srv.assertNoUnknown(t)
}

func TestHomeRenameThisDeviceSendsName(t *testing.T) {
	v := testHomeView()
	v.People = []homePeer{{Name: "pontus-mac", Fingerprint: strings.Repeat("a", 64), Mine: true}}
	srv := newFakeHomeServer(t, v)
	m := newHomeModel(context.Background(), srv.state, false)
	m.hasView = true
	m.applyView(v)

	// E works with a device selected too, and opens this device's name.
	next, _ := m.Update(runeKey('E'))
	m = next.(homeModel)
	if m.prompt != promptRename || !m.renameSelf || m.input != "Desk" {
		t.Fatalf("E should rename this device, got prompt=%d self=%v input=%q", m.prompt, m.renameSelf, m.input)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	m = next.(homeModel)
	for _, r := range "Studio" {
		next, _ = m.Update(runeKey(r))
		m = next.(homeModel)
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = execBatchActions(t, next.(homeModel), cmd)
	if got := srv.lastRequest(); got.Path != "/v1/self/name" || got.Body["name"] != "Studio" {
		t.Fatalf("unexpected self name request: %+v", got)
	}
	srv.assertNoUnknown(t)
}

func TestHomeHideClearAndUndoReceived(t *testing.T) {
	now := time.Unix(5000, 0)
	v := testHomeView()
	v.Received = []homeReceived{
		{TransferKey: "k-1-0", Digest: "d0", Name: "a.txt", Kind: "file", Size: 10, Sender: "Pontus", Received: "2026-12-26T10:00:00Z"},
		{TransferKey: "k-1-1", Digest: "d1", Name: "b.txt", Kind: "file", Size: 10, Sender: "Pontus", Received: "2026-12-26T10:00:00Z"},
		{TransferKey: "t-9", Digest: "dt", Kind: "text", Size: 5, Sender: "Pontus", Received: "2026-12-26T11:00:00Z"},
	}
	srv := newFakeHomeServer(t, v)
	m := newHomeModel(context.Background(), srv.state, false)
	m.now = func() time.Time { return now }
	m.hasView = true
	m.applyView(v)

	// d hides every file of the selected transfer, one call per file.
	next, cmd := m.Update(runeKey('d'))
	m = execBatchActions(t, next.(homeModel), cmd)
	dismissed := map[string]string{}
	for _, r := range srv.all() {
		if r.Path == "/v1/inbox/dismiss" {
			dismissed[r.Body["transfer_key"].(string)] = r.Body["expected_digest"].(string)
		}
	}
	if len(dismissed) != 2 || dismissed["k-1-0"] != "d0" || dismissed["k-1-1"] != "d1" {
		t.Fatalf("expected one dismiss per file of the transfer, got %v", dismissed)
	}

	// u within six seconds brings each item back.
	now = now.Add(2 * time.Second)
	next, cmd = m.Update(runeKey('u'))
	m = execBatchActions(t, next.(homeModel), cmd)
	restored := 0
	for _, r := range srv.all() {
		if r.Path == "/v1/inbox/restore" {
			restored++
		}
	}
	if restored != 2 {
		t.Fatalf("expected two restore calls, got %d", restored)
	}

	// D clears the whole list in one call and leaves the files alone.
	next, cmd = m.Update(runeKey('D'))
	m = execBatchActions(t, next.(homeModel), cmd)
	clears := 0
	for _, r := range srv.all() {
		if r.Path == "/v1/inbox/clear" {
			clears++
		}
	}
	if clears != 1 {
		t.Fatalf("expected one clear call, got %d", clears)
	}

	// After six seconds u does nothing, and the key line stops offering it.
	now = now.Add(7 * time.Second)
	if m.canUndo() || strings.Contains(m.View(), "u Undo") {
		t.Fatalf("undo should expire after six seconds:\n%s", m.View())
	}
	next, cmd = m.Update(runeKey('u'))
	if cmd != nil {
		t.Fatal("u after six seconds should not restore anything")
	}
	srv.assertNoUnknown(t)
}

func TestHomeFolderRequestYesAndNo(t *testing.T) {
	now := time.Unix(6000, 0)
	fp := strings.Repeat("c", 64)
	v := testHomeView()
	v.SyncAsks = []homeSyncAsk{{ID: "ask-1", Peer: "pontus-mac", Label: "Office Mac", Fingerprint: fp, Name: "photos"}}
	srv := newFakeHomeServer(t, v)
	m := newHomeModel(context.Background(), srv.state, false)
	m.now = func() time.Time { return now }
	m.hasView = true
	m.applyView(v)

	if view := m.View(); !strings.Contains(view, "Office Mac wants to keep 'photos' in sync here") || !strings.Contains(view, "n Not now") {
		t.Fatalf("folder request not shown:\n%s", view)
	}
	// Enter never answers, and keys inside the guard are ignored.
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil {
		t.Fatal("Enter answered a folder request")
	}
	if next, cmd := m.Update(runeKey('y')); cmd != nil || next.(homeModel).prompt == promptFolder {
		t.Fatal("answered or asked for a folder inside the guard")
	}
	now = now.Add(600 * time.Millisecond)

	// y asks for a folder, then accept sends the root.
	next, _ := m.Update(runeKey('y'))
	m = next.(homeModel)
	if m.prompt != promptFolder || !strings.Contains(m.View(), "Which folder for 'photos'?") || strings.Contains(m.View(), "Someone is asking") {
		t.Fatalf("y should ask for a folder:\n%s", m.View())
	}
	root := t.TempDir()
	for _, r := range root {
		next, _ = m.Update(runeKey(r))
		m = next.(homeModel)
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = execBatchActions(t, next.(homeModel), cmd)
	got := srv.lastRequest()
	if got.Path != "/v1/sync/answer" || got.Body["id"] != "ask-1" || got.Body["accept"] != true || got.Body["root"] != root {
		t.Fatalf("unexpected accept request: %+v", got)
	}
	if len(m.view.SyncAsks) != 0 || m.prompt != promptNone {
		t.Fatalf("accepted request should leave the screen, prompt=%d", m.prompt)
	}

	// n declines with accept false and no root.
	v.SyncAsks = []homeSyncAsk{{ID: "ask-2", Peer: "pontus-mac", Fingerprint: fp, Name: "music"}}
	m.applyView(v)
	now = now.Add(600 * time.Millisecond)
	next, cmd = m.Update(runeKey('n'))
	m = execBatchActions(t, next.(homeModel), cmd)
	got = srv.lastRequest()
	if _, hasRoot := got.Body["root"]; got.Path != "/v1/sync/answer" || got.Body["id"] != "ask-2" || got.Body["accept"] != false || hasRoot {
		t.Fatalf("unexpected decline request: %+v", got)
	}
	srv.assertNoUnknown(t)
}

func TestHomeTailnetNeedsMeDropDimmedAndInstall(t *testing.T) {
	v := testHomeView()
	v.Tailnet = []homeTailnet{
		{Name: "win-rig", Device: "computer", OS: "windows", Online: true},
		{Name: "offline-box", Device: "computer", OS: "linux", Online: false},
		{Name: "pixel", Device: "phone", OS: "android", Online: true},
	}
	srv := newFakeHomeServer(t, v)
	m := newHomeModel(context.Background(), srv.state, true)
	m.hasView = true
	m.applyView(v)

	view := m.View()
	if !strings.Contains(view, "win-rig, needs MeDrop") || !strings.Contains(view, "pixel, needs MeDrop") {
		t.Fatalf("online tailnet devices should be listed:\n%s", view)
	}
	if strings.Contains(view, "offline-box") {
		t.Fatalf("offline tailnet device should not be listed:\n%s", view)
	}
	if !strings.Contains(view, "\x1b[2m") {
		t.Fatal("tailnet devices should be dimmed")
	}

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(homeModel)
	if want := "irm https://moneytosms.github.io/MeDrop/install.ps1 | iex"; !strings.Contains(m.View(), want) {
		t.Fatalf("Windows device should get the PowerShell command:\n%s", m.View())
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(homeModel)
	next, _ = m.Update(runeKey('j'))
	m = next.(homeModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(homeModel)
	if !strings.Contains(m.View(), "moneytosms.github.io/MeDrop") || strings.Contains(m.View(), "install.sh") {
		t.Fatalf("phone should get the web address:\n%s", m.View())
	}
	if len(srv.all()) != 0 {
		t.Fatalf("install screens should not call the engine: %+v", srv.all())
	}
}

func TestHomeHostileLabelsPrintSafely(t *testing.T) {
	v := testHomeView()
	v.People = []homePeer{{Name: "pontus\x1b[31m", Label: "Off\x1b]0;x\x07ice\u202e Mac", Fingerprint: strings.Repeat("a", 64)}}
	v.Tailnet = []homeTailnet{{Name: "rig\x1b[2J", Device: "computer", OS: "linux", Online: true}}
	v.SyncAsks = []homeSyncAsk{{ID: "s", Label: "Bo\x1b[0mb", Name: "pho\x1b[31mtos"}}
	asksOnly := v.SyncAsks
	v.SyncAsks = nil
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.hasView = true
	m.applyView(v)
	view := m.View()
	if strings.Contains(view, "\x1b") || strings.Contains(view, "\u202e") || strings.Contains(view, "\x07") {
		t.Fatalf("escape or control text leaked:\n%q", view)
	}
	if !strings.Contains(view, "Office Mac") || !strings.Contains(view, "rig, needs MeDrop") {
		t.Fatalf("cleaned names missing:\n%s", view)
	}

	// The folder request covers the list, so check its text on its own.
	asks := newHomeModel(context.Background(), t.TempDir(), false)
	asks.hasView = true
	asks.applyView(homeView{Revision: "rev-2", Listening: homeListening{Asked: true, On: true, Reachable: true}, SyncAsks: asksOnly})
	sync := asks.View()
	if strings.Contains(sync, "\x1b") {
		t.Fatalf("folder request leaked escapes:\n%q", sync)
	}
	if !strings.Contains(sync, "Bob wants to keep 'photos' in sync here") {
		t.Fatalf("folder request not cleaned:\n%s", sync)
	}
}

func TestHomeFooterOnlyOffersKeysThatWork(t *testing.T) {
	now := time.Unix(7000, 0)
	v := testHomeView()
	m := newHomeModel(context.Background(), t.TempDir(), false)
	m.now = func() time.Time { return now }
	m.hasView = true
	m.applyView(v)
	if view := m.View(); strings.Contains(view, "D Clear") || strings.Contains(view, "e Rename") || strings.Contains(view, "u Undo") {
		t.Fatalf("footer offers keys that do nothing:\n%s", view)
	}

	v.People = []homePeer{{Name: "pontus", Fingerprint: strings.Repeat("a", 64), Mine: true}}
	v.Received = []homeReceived{{TransferKey: "t-1", Digest: "d", Kind: "text", Size: 3, Received: "2026-12-26T10:00:00Z"}}
	m.applyView(v)
	if view := m.View(); !strings.Contains(view, "e Rename") || !strings.Contains(view, "D Clear list") {
		t.Fatalf("footer should offer rename and clear:\n%s", view)
	}
	m.cursor = len(m.rows) - 1
	m.selectedKey = m.rows[m.cursor].key
	if view := m.View(); !strings.Contains(view, "d Hide") || strings.Contains(view, "e Rename") {
		t.Fatalf("footer should offer hide on a received row:\n%s", view)
	}
	next, cmd := m.Update(runeKey('d'))
	m = next.(homeModel)
	if cmd == nil || !strings.Contains(m.View(), "u Undo") {
		t.Fatalf("footer should offer undo right after hiding:\n%s", m.View())
	}
	for _, sz := range []struct{ w, h int }{{80, 24}, {120, 40}} {
		m.width, m.height = sz.w, sz.h
		assertHomeFits(t, m.View(), sz.w, sz.h)
	}
}
