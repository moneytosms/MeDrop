package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

type v11FakeServer struct {
	server *httptest.Server
	state  string

	mu          sync.Mutex
	vis         string
	visStatus   int
	remote      client.RemoteState
	remoteCode  int
	clip        client.SharedClipboard
	clipCode    int
	guest       *client.GuestPage
	guestCode   int
	lsCode      int
	lsErrMsg    string
	lsCalls     []map[string]any
	deleteGuest int
	visCalls    []string
}

func newV11FakeServer(t *testing.T) *v11FakeServer {
	t.Helper()
	f := &v11FakeServer{
		vis:       client.VisibilityEveryone,
		visStatus: http.StatusOK,
		remote:    client.RemoteState{On: true, State: client.RemoteReady},
		clip:      client.SharedClipboard{On: false},
		lsCode:    http.StatusAccepted,
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/visibility":
			if f.visStatus != http.StatusOK {
				msg := "not available yet"
				if f.visStatus == http.StatusConflict {
					msg = "this device was started on one fixed address"
				}
				http.Error(w, msg, f.visStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"mode": f.vis})
		case "POST /v1/visibility":
			if f.visStatus != http.StatusOK {
				msg := "not available yet"
				if f.visStatus == http.StatusConflict {
					msg = "this device was started on one fixed address"
				}
				http.Error(w, msg, f.visStatus)
				return
			}
			var q struct {
				Mode string `json:"mode"`
			}
			_ = json.NewDecoder(r.Body).Decode(&q)
			f.vis = q.Mode
			f.visCalls = append(f.visCalls, q.Mode)
			_ = json.NewEncoder(w).Encode(map[string]string{"mode": f.vis})
		case "GET /v1/remote":
			if f.remoteCode != 0 {
				http.Error(w, "not available yet", f.remoteCode)
				return
			}
			_ = json.NewEncoder(w).Encode(f.remote)
		case "POST /v1/remote":
			if f.remoteCode != 0 {
				http.Error(w, "not available yet", f.remoteCode)
				return
			}
			var q struct {
				On bool `json:"on"`
			}
			_ = json.NewDecoder(r.Body).Decode(&q)
			if q.On {
				f.remote = client.RemoteState{On: true, State: client.RemoteConnecting}
			} else {
				f.remote = client.RemoteState{On: false, State: client.RemoteOff}
			}
			_ = json.NewEncoder(w).Encode(f.remote)
		case "GET /v1/clipboard/shared":
			if f.clipCode != 0 {
				http.Error(w, "not available yet", f.clipCode)
				return
			}
			_ = json.NewEncoder(w).Encode(f.clip)
		case "POST /v1/clipboard/shared":
			if f.clipCode != 0 {
				http.Error(w, "not available yet", f.clipCode)
				return
			}
			var q struct {
				On bool `json:"on"`
			}
			_ = json.NewDecoder(r.Body).Decode(&q)
			f.clip.On = q.On
			_ = json.NewEncoder(w).Encode(f.clip)
		case "GET /v1/guest":
			if f.guestCode != 0 {
				http.Error(w, "not available yet", f.guestCode)
				return
			}
			if f.guest == nil {
				_, _ = w.Write([]byte("null"))
				return
			}
			_ = json.NewEncoder(w).Encode(f.guest)
		case "POST /v1/guest":
			if f.guestCode != 0 {
				http.Error(w, "not available yet", f.guestCode)
				return
			}
			var q struct {
				Paths []string `json:"paths"`
			}
			_ = json.NewDecoder(r.Body).Decode(&q)
			files := make([]string, 0, len(q.Paths))
			for _, p := range q.Paths {
				files = append(files, filepath.Base(p))
			}
			f.guest = &client.GuestPage{
				URL:     "http://192.168.1.20:49880/g/abc123",
				Expires: time.Now().Add(10 * time.Minute),
				Files:   files,
				Visited: false,
			}
			_ = json.NewEncoder(w).Encode(f.guest)
		case "DELETE /v1/guest":
			if f.guestCode != 0 {
				http.Error(w, "not available yet", f.guestCode)
				return
			}
			f.deleteGuest++
			f.guest = nil
			w.WriteHeader(http.StatusNoContent)
		case "POST /v1/localsend/send":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.lsCalls = append(f.lsCalls, body)
			if f.lsCode != http.StatusAccepted {
				msg := f.lsErrMsg
				if msg == "" {
					msg = "not available yet"
				}
				http.Error(w, msg, f.lsCode)
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"ls-job-1"}`))
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	t.Cleanup(f.server.Close)
	state := t.TempDir()
	_ = os.WriteFile(filepath.Join(state, "control.addr"), []byte(strings.TrimPrefix(f.server.URL, "http://")), 0o600)
	_ = os.WriteFile(filepath.Join(state, "control.token"), []byte("tok"), 0o600)
	f.state = state
	return f
}

func runBatch(t *testing.T, m homeModel, cmd tea.Cmd) homeModel {
	t.Helper()
	if cmd == nil {
		return m
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if c != nil {
				u, _ := m.Update(c())
				m = u.(homeModel)
			}
		}
		return m
	}
	u, _ := m.Update(msg)
	return u.(homeModel)
}

func TestHomeSettingsVisibilityRemoteClipboard(t *testing.T) {
	srv := newV11FakeServer(t)
	m := newHomeModel(context.Background(), srv.state, false)
	m.width, m.height = 60, 20
	m.hasView = true
	m.view = homeView{
		Self:       homeSelf{Name: "Desk"},
		Visibility: client.VisibilityEveryone,
		Listening:  homeListening{Asked: true, On: true, Reachable: true},
	}

	u, cmd := m.Update(runeKey('S'))
	m = runBatch(t, u.(homeModel), cmd)
	view := m.View()
	for _, want := range []string{
		"Who can send to me",
		"Everyone nearby",
		"People nearby see this device. You accept each time.",
		"Send over the internet",
		"Ready",
		"Shared clipboard",
		"Off",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in settings view:\n%s", want, view)
		}
	}
	assertFitsAndNoANSI(t, view, 60, 20)

	// Cycle Who can send to me: everyone -> mine -> off.
	u, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = runBatch(t, u.(homeModel), cmd)
	if !strings.Contains(m.View(), "My devices") || !strings.Contains(m.View(), "Only devices you added can see it.") {
		t.Fatalf("expected My devices:\n%s", m.View())
	}
	u, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = runBatch(t, u.(homeModel), cmd)
	if !strings.Contains(m.View(), "Nothing can arrive.") {
		t.Fatalf("expected Off description:\n%s", m.View())
	}

	// Toggle remote off.
	u, _ = m.Update(runeKey('j'))
	m = u.(homeModel)
	u, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = runBatch(t, u.(homeModel), cmd)
	if m.hsettings.remote.On || remoteStateLabel(m.hsettings.remote) != "Off" {
		t.Fatalf("expected remote off, got %+v", m.hsettings.remote)
	}
	// Toggle remote back on -> connecting.
	u, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = runBatch(t, u.(homeModel), cmd)
	if !strings.Contains(m.View(), "Connecting") {
		t.Fatalf("expected Connecting:\n%s", m.View())
	}
	// Blocked label matches desktop wording.
	if got := remoteStateLabel(client.RemoteState{On: true, State: client.RemoteBlocked}); got != "This network does not allow it" {
		t.Fatalf("unexpected blocked label: %q", got)
	}

	// Toggle shared clipboard on.
	u, _ = m.Update(runeKey('j'))
	m = u.(homeModel)
	u, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = runBatch(t, u.(homeModel), cmd)
	if !m.hsettings.clipboard.On {
		t.Fatal("expected shared clipboard on")
	}

	// Back to home shows quiet Off line since visibility is now off.
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = u.(homeModel)
	homeStr := m.View()
	if !strings.Contains(homeStr, "Off · nothing can arrive · r Turn on") {
		t.Fatalf("expected quiet Off line on home:\n%s", homeStr)
	}
	assertFitsAndNoANSI(t, homeStr, 60, 20)
}

func TestHomeSettings501AndFixed(t *testing.T) {
	srv := newV11FakeServer(t)
	srv.visStatus = http.StatusConflict
	srv.remoteCode = http.StatusNotImplemented
	srv.clipCode = http.StatusNotImplemented
	m := newHomeModel(context.Background(), srv.state, false)
	m.width, m.height = 60, 20
	m.hasView = true
	m.view = homeView{
		Self:       homeSelf{Name: "Desk"},
		Visibility: client.VisibilityEveryone,
		Listening:  homeListening{Asked: true, On: true, Reachable: true, Fixed: true},
	}

	u, cmd := m.Update(runeKey('S'))
	m = runBatch(t, u.(homeModel), cmd)
	view := m.View()
	if !strings.Contains(view, "Managed by how MeDrop was started") || !strings.Contains(view, "changed here.") {
		t.Fatalf("missing fixed visibility note:\n%s", view)
	}
	if !strings.Contains(view, "This isn't available yet.") {
		t.Fatalf("missing 501 plain message:\n%s", view)
	}
}

func TestHomeInternetLabelAndLocalSendFlow(t *testing.T) {
	srv := newV11FakeServer(t)
	m := newHomeModel(context.Background(), srv.state, false)
	m.width, m.height = 60, 20
	m.hasView = true
	m.applyView(homeView{
		Self:       homeSelf{Name: "Desk"},
		Visibility: client.VisibilityEveryone,
		Listening:  homeListening{Asked: true, On: true, Reachable: true},
		People: []homePeer{
			{Name: "Laptop", Fingerprint: strings.Repeat("a", 64), Mine: true, Presence: "ready", Via: "internet"},
			{Name: "Tablet", Fingerprint: strings.Repeat("b", 64), Mine: true, Presence: "ready", Via: "lan"},
		},
		Nearby: []homeNearby{
			{Name: "Pixel\x1b[31m", Address: "192.168.1.9:53317", App: "localsend", ID: "ls-9"},
		},
	})
	homeStr := m.View()
	if !strings.Contains(homeStr, "Over the internet") {
		t.Fatalf("expected Over the internet label:\n%s", homeStr)
	}
	if strings.Contains(homeStr, "\x1b") {
		t.Fatalf("ANSI/escape leaked:\n%q", homeStr)
	}
	if !strings.Contains(homeStr, "LocalSend") {
		t.Fatalf("expected LocalSend marker under Nearby:\n%s", homeStr)
	}
	assertFitsAndNoANSI(t, homeStr, 60, 20)

	// Move cursor to LocalSend device and open send menu.
	u, _ := m.Update(runeKey('j'))
	m = u.(homeModel)
	u, _ = m.Update(runeKey('j'))
	m = u.(homeModel)
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = u.(homeModel)
	if !m.targetLocalSend || !strings.Contains(m.View(), "LocalSend") {
		t.Fatalf("expected LocalSend send menu:\n%s", m.View())
	}

	// Send text.
	u, _ = m.Update(runeKey('t'))
	m = u.(homeModel)
	for _, r := range "hello" {
		u, _ = m.Update(runeKey(r))
		m = u.(homeModel)
	}
	u, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = runBatch(t, u.(homeModel), cmd)
	if len(srv.lsCalls) != 1 || srv.lsCalls[0]["id"] != "ls-9" || srv.lsCalls[0]["text"] != "hello" {
		t.Fatalf("unexpected LocalSend call: %+v", srv.lsCalls)
	}

	// Progress from home.sending matches tracked job ID.
	m.applyView(homeView{
		Self:       homeSelf{Name: "Desk"},
		Visibility: client.VisibilityEveryone,
		Listening:  homeListening{Asked: true, On: true, Reachable: true},
		Nearby:     []homeNearby{{Name: "Pixel", App: "localsend", ID: "ls-9"}},
		Sending:    []homeSend{{ID: "ls-job-1", Kind: "text", State: "done"}},
	})
	if !strings.Contains(m.View(), "Sent") {
		t.Fatalf("expected LocalSend Sent state:\n%s", m.View())
	}

	// Declined / no answer / device gone / 501 messages.
	srv.lsCode = http.StatusNotFound
	srv.lsErrMsg = "device not found"
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = u.(homeModel)
	u, _ = m.Update(runeKey('f'))
	m = u.(homeModel)
	for _, r := range "/tmp/photo.jpg" {
		u, _ = m.Update(runeKey(r))
		m = u.(homeModel)
	}
	u, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = runBatch(t, u.(homeModel), cmd)
	if !strings.Contains(m.actionErr, "no longer nearby") {
		t.Fatalf("expected device gone message, got %q", m.actionErr)
	}
	srv.lsCode = http.StatusNotImplemented
	u, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = runBatch(t, u.(homeModel), cmd)
	if m.actionErr != notAvailMsg {
		t.Fatalf("expected 501 message, got %q", m.actionErr)
	}
}

func TestHomeGuestPhoneQRAndClose(t *testing.T) {
	srv := newV11FakeServer(t)
	m := newHomeModel(context.Background(), srv.state, false)
	m.width, m.height = 60, 20
	m.hasView = true
	m.view = homeView{
		Self:       homeSelf{Name: "Desk"},
		Visibility: client.VisibilityEveryone,
		Listening:  homeListening{Asked: true, On: true, Reachable: true},
	}

	u, cmd := m.Update(runeKey('g'))
	m = runBatch(t, u.(homeModel), cmd)
	if !strings.Contains(m.View(), "Leave blank to receive files") {
		t.Fatalf("expected guest open prompt:\n%s", m.View())
	}
	// Receive-only open.
	u, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = runBatch(t, u.(homeModel), cmd)
	view := m.View()
	if !strings.Contains(view, "█") {
		t.Fatalf("expected QR blocks in 60x20 guest view:\n%s", view)
	}
	for _, want := range []string{"http://192.168.1.20:49880", "/g/abc123", "Waiting for a phone", "Receive only"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in guest view:\n%s", want, view)
		}
	}
	assertFitsAndNoANSI(t, view, 60, 20)

	// Mark visited.
	m.view.Guest.Visited = true
	if !strings.Contains(m.View(), "Opened by a phone") {
		t.Fatalf("expected visited status:\n%s", m.View())
	}

	// Verify quiet-zone polarity: dark terminals paint light quiet zone with █,
	// light terminals leave light quiet zone as spaces.
	lightLines, ok := renderTerminalQR("http://192.168.1.20:49880/g/abc123", 60, 17, true)
	darkLines, ok2 := renderTerminalQR("http://192.168.1.20:49880/g/abc123", 60, 17, false)
	if !ok || !ok2 || strings.Join(lightLines, "\n") == strings.Join(darkLines, "\n") {
		t.Fatalf("expected distinct light and dark QR output (ok=%v ok2=%v)", ok, ok2)
	}
	if !strings.HasPrefix(darkLines[0], "█") || !strings.HasPrefix(lightLines[0], " ") {
		t.Fatalf("wrong QR quiet-zone polarity: dark[0]=%q light[0]=%q", darkLines[0], lightLines[0])
	}
	if !isLightColorFGBG("0;15") || isLightColorFGBG("15;0") {
		t.Fatal("COLORFGBG light/dark detection broken")
	}

	// Close guest.
	u, cmd = m.Update(runeKey('c'))
	m = runBatch(t, u.(homeModel), cmd)
	if srv.deleteGuest != 1 || m.view.Guest != nil {
		t.Fatalf("guest did not close: deletes=%d guest=%+v", srv.deleteGuest, m.view.Guest)
	}

	// Return home, then reopen guest with 501 handled plainly.
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = u.(homeModel)
	srv.guestCode = http.StatusNotImplemented
	u, cmd = m.Update(runeKey('g'))
	m = runBatch(t, u.(homeModel), cmd)
	if !strings.Contains(m.View(), notAvailMsg) {
		t.Fatalf("expected 501 on guest:\n%s", m.View())
	}
}

func TestIncomingReviewOmitsEmptyLocalSendIdentity(t *testing.T) {
	id := strings.Repeat("a", 64)
	lsNotice := client.IncomingNotice{
		ID:             id,
		Peer:           "Phone (LocalSend)",
		TransferKey:    "localsend-" + id,
		Name:           "photo.jpg",
		Kind:           "file",
		ConflictPolicy: "rename",
		State:          "pending",
		Expires:        time.Now().Add(time.Minute),
	}
	lines := strings.Join(incomingReviewLines(lsNotice, "approve"), "\n")
	if strings.Contains(lines, "Fingerprint:") || strings.Contains(lines, "SHA-256:") || strings.Contains(strings.ToLower(lines), "remember") {
		t.Fatalf("LocalSend review must omit identity/digest/remember:\n%s", lines)
	}

	pairedNotice := lsNotice
	pairedNotice.Fingerprint = strings.Repeat("b", 64)
	pairedNotice.Digest = strings.Repeat("c", 64)
	pairedLines := strings.Join(incomingReviewLines(pairedNotice, "approve"), "\n")
	if !strings.Contains(pairedLines, "Fingerprint: "+pairedNotice.Fingerprint) || !strings.Contains(pairedLines, "SHA-256: "+pairedNotice.Digest) {
		t.Fatalf("paired review must keep fingerprint and digest:\n%s", pairedLines)
	}
}

func TestFriendlyFeatureErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&client.HTTPError{Status: 501, StatusText: "501 Not Implemented", Message: "not available yet"}, notAvailMsg},
		{&client.HTTPError{Status: 404, StatusText: "404 Not Found", Message: "device not found"}, "That device is no longer nearby"},
		{&client.HTTPError{Status: 409, StatusText: "409 Conflict", Message: "this device was started on one fixed address"}, visFixedNote},
		{client.ErrNotAvailable, notAvailMsg},
	} {
		if got := friendlyFeatureError(tc.err); got != tc.want {
			t.Fatalf("friendlyFeatureError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func assertFitsAndNoANSI(t *testing.T, view string, maxW, maxH int) {
	t.Helper()
	if strings.Contains(view, "\x1b") {
		t.Fatalf("unexpected ANSI escape in NO_COLOR view:\n%q", view)
	}
	lines := strings.Split(view, "\n")
	if len(lines) > maxH {
		t.Fatalf("height %d exceeds %d:\n%s", len(lines), maxH, view)
	}
	for i, line := range lines {
		if w := displayWidth(line); w > maxW {
			t.Fatalf("line %d width %d exceeds %d: %q", i, w, maxW, line)
		}
	}
}
