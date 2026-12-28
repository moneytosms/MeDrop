package core

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	satomic "sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/clipboard"
)

func shareSwitch(t *testing.T, d *testDaemon, on bool) {
	t.Helper()
	post(t, d, "/v1/clipboard/shared", map[string]bool{"on": on}, 200)
}

func shareCopy(t *testing.T, d *testDaemon, kind, text string, picture []byte) {
	t.Helper()
	post(t, d, "/v1/clipboard/shared/copy", map[string]any{"kind": kind, "text": text, "picture": picture}, 200)
}

func shareText(t *testing.T, d *testDaemon, text string) { shareCopy(t, d, "text", text, nil) }

// shareGet reads content, which may be larger than callControl allows.
func shareGet(t *testing.T, d *testDaemon, method, path string) sharedContent {
	t.Helper()
	req, _ := http.NewRequest(method, "http://"+d.addr+path, nil)
	req.Header.Set("Authorization", "Bearer "+d.token)
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out sharedContent
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&out) != nil {
		t.Fatalf("%s: %d", path, res.StatusCode)
	}
	return out
}

// count is how many copies have arrived, without waiting.
func arrived(t *testing.T, d *testDaemon) int64 {
	t.Helper()
	return shareGet(t, d, "GET", "/v1/clipboard/shared/next").N
}

// held is what a device would paste now: only call once something arrived.
func held(t *testing.T, d *testDaemon) sharedContent {
	t.Helper()
	return shareGet(t, d, "GET", "/v1/clipboard/shared/next?after=0")
}

func waitText(t *testing.T, d *testDaemon, want string) sharedContent {
	t.Helper()
	var got sharedContent
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if arrived(t, d) > 0 {
			if got = held(t, d); got.Text == want {
				return got
			}
		}
	}
	t.Fatalf("never received %.60q, holds %.60q", want, got.Text)
	return got
}

// quiet fails if anything arrives within a send attempt or two.
func quiet(t *testing.T, devices ...*testDaemon) {
	t.Helper()
	before := make([]int64, len(devices))
	for i, d := range devices {
		before[i] = arrived(t, d)
	}
	time.Sleep(1500 * time.Millisecond)
	for i, d := range devices {
		if n := arrived(t, d); n != before[i] {
			t.Fatalf("device %d received %d copies it should not have", i, n-before[i])
		}
	}
}

func sharing(t *testing.T) (*testDaemon, *testDaemon) {
	t.Helper()
	t.Setenv(identityBackendEnv, "file")
	a, b := startDaemonPair(t)
	shareSwitch(t, a, true)
	shareSwitch(t, b, true)
	return a, b
}

// away makes a's record of b point where nothing listens; back restores it.
func away(t *testing.T, a, b *testDaemon) (back func()) {
	t.Helper()
	gone := b.status
	gone.Address = "127.0.0.1:1"
	post(t, a, "/v1/peers", gone, 200)
	return func() { post(t, a, "/v1/peers", b.status, 200) }
}

func TestSharedClipboardSwitchAndArrival(t *testing.T) {
	t.Setenv(identityBackendEnv, "file")
	a, b := startDaemonPair(t)
	code, raw := callControl(a, "GET", "/v1/clipboard/shared", nil)
	if code != 200 || strings.TrimSpace(string(raw)) != `{"on":false}` {
		t.Fatalf("not off by default: %d %s", code, raw)
	}
	shareText(t, a, "while off")
	shareSwitch(t, a, true)
	shareText(t, a, "only here is on")
	quiet(t, b)
	shareSwitch(t, b, true)
	quiet(t, b) // a copy refused while off is not offered again
	start := time.Now()
	shareText(t, a, "https://example.com/page")
	got := waitText(t, b, "https://example.com/page")
	if took := time.Since(start); took > time.Second {
		t.Fatalf("took %s", took)
	}
	if got.Kind != "link" || got.From != "A" {
		t.Fatalf("%+v", got)
	}
	var view sharedView
	code, raw = callControl(b, "GET", "/v1/clipboard/shared", nil)
	if code != 200 || json.Unmarshal(raw, &view) != nil || !view.On || view.Last == nil || view.Last.From != "A" || view.Last.Kind != "link" || time.Since(view.Last.At) > time.Minute {
		t.Fatalf("view: %s", raw)
	}
	for _, body := range []string{"{}", `{"on":1}`, `{"on":true,"x":1}`, `{"on":true}{}`} {
		if code, _ := callControl(b, "POST", "/v1/clipboard/shared", []byte(body)); code != 400 {
			t.Fatalf("accepted %s: %d", body, code)
		}
	}
}

func TestSharedClipboardSwitchSurvivesRestart(t *testing.T) {
	t.Setenv(identityBackendEnv, "file")
	dir := canonicalTempDir(t)
	a, stop := startBlockFixture(t, dir, "A")
	shareSwitch(t, a, true)
	stop()
	_ = os.Remove(filepath.Join(dir, "control.addr"))
	a, stop = startBlockFixture(t, dir, "A")
	if !shareGet(t, a, "GET", "/v1/clipboard/shared").On {
		t.Fatal("switch forgotten")
	}
	shareSwitch(t, a, false)
	stop()
	_ = os.Remove(filepath.Join(dir, "control.addr"))
	a, _ = startBlockFixture(t, dir, "A")
	if shareGet(t, a, "GET", "/v1/clipboard/shared").On {
		t.Fatal("came back on")
	}
}

func TestSharedClipboardThreeDevicesNoLoop(t *testing.T) {
	a, b := sharing(t)
	c := startAlone(t, "C", "127.0.0.1:0")
	for _, d := range []*testDaemon{a, b} {
		post(t, d, "/v1/peers", c.status, 200)
		post(t, c, "/v1/peers", d.status, 200)
	}
	shareSwitch(t, c, true)

	shareText(t, a, "from a")
	waitText(t, b, "from a")
	waitText(t, c, "from a")
	shareText(t, b, "from a") // the app reporting what it just pasted
	shareText(t, c, "from a")
	quiet(t, a, b, c)
	if arrived(t, a) != 0 || arrived(t, b) != 1 || arrived(t, c) != 1 {
		t.Fatal("a copy went round")
	}

	shareText(t, b, "from b, after receiving")
	waitText(t, a, "from b, after receiving")
	waitText(t, c, "from b, after receiving")

	devices := []*testDaemon{a, b, c}
	for round := range 3 {
		var wg sync.WaitGroup
		for i, d := range devices {
			wg.Go(func() { shareText(t, d, fmt.Sprintf("round %d device %d", round, i)) })
		}
		wg.Wait()
		time.Sleep(1500 * time.Millisecond)
		winner := 0
		for i, d := range devices {
			if d.status.Fingerprint > devices[winner].status.Fingerprint {
				winner = i
			}
		}
		// Copies made together: whichever wins, everyone agrees. The winner
		// holds its own, so the two others must both hold it.
		want := fmt.Sprintf("round %d device %d", round, winner)
		for i, d := range devices {
			if i != winner {
				waitText(t, d, want)
			} else if got := held(t, d); got.Text != "" {
				t.Fatalf("round %d: winner was overwritten with %q", round, got.Text)
			}
		}
	}
}

func TestSharedClipboardContent(t *testing.T) {
	a, b := sharing(t)
	unusual := "\ufeff emoji \U0001F680 rtl \u05e9\u05dc\u05d5\u05dd \u202e tab\t crlf\r\n ctrl\x01 <script> \\ \" \u2028 end "
	shareText(t, a, unusual)
	if got := waitText(t, b, unusual); got.Kind != "text" {
		t.Fatal(got.Kind)
	}
	full := strings.Repeat("\x01", clipboard.SharedTextLimit) // worst case as JSON
	shareText(t, a, full)
	waitText(t, b, full)

	picture := makeTestPNG(t, 1400, 1400, true)
	if len(picture) < 1<<20 || len(picture) > clipboard.SharedPictureLimit {
		t.Fatalf("test picture is %d bytes", len(picture))
	}
	n := arrived(t, b)
	shareCopy(t, a, "picture", "", picture)
	waitFor(t, "picture", func() bool { return arrived(t, b) > n })
	if got := held(t, b); got.Kind != "picture" || !bytes.Equal(got.Picture, picture) || got.Text != "" {
		t.Fatalf("picture changed: %s %d", got.Kind, len(got.Picture))
	}

	// Huge, garbage and unshared copies are never sent.
	over := append(append([]byte{}, picture...), make([]byte, clipboard.SharedPictureLimit)...)[:clipboard.SharedPictureLimit+1]
	shareText(t, a, strings.Repeat("x", clipboard.SharedTextLimit+1))
	shareCopy(t, a, "picture", "", over)
	shareCopy(t, a, "picture", "", makePNGBombHeader(60000, 60000))
	shareCopy(t, a, "picture", "", []byte("not a picture"))
	shareText(t, a, "nul\x00byte")
	shareText(t, a, "")
	shareCopy(t, a, "other", "a password that was marked concealed", nil)
	quiet(t, b)
	if code, _ := callControl(a, "POST", "/v1/clipboard/shared/copy", []byte(`{"kind":"files"}`)); code != 400 {
		t.Fatal("unknown kind accepted")
	}
	if code, _ := callControl(a, "POST", "/v1/clipboard/shared/copy", bytes.Repeat([]byte(" "), sharedControlLimit+1)); code != 400 {
		t.Fatal("oversized request accepted")
	}
}

func TestSharedClipboardLeavesNoTrace(t *testing.T) {
	a, b := sharing(t)
	const secret = "do-not-keep-this-anywhere-4471"
	shareText(t, a, secret)
	waitText(t, b, secret)
	for _, d := range []*testDaemon{a, b} {
		err := filepath.WalkDir(d.dir, func(path string, e fs.DirEntry, err error) error {
			// Windows does not let anyone read a locked file. SQLite's shared
			// memory index is locked too and never holds content.
			if err != nil || !e.Type().IsRegular() || e.Name() == "running.lock" || strings.HasSuffix(e.Name(), "-shm") {
				return err
			}
			raw, err := os.ReadFile(path)
			if err == nil && bytes.Contains(raw, []byte(secret)) {
				t.Errorf("content stored in %s", path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/v1/inbox", "/v1/queue", "/v1/home", "/v1/clipboard/history"} {
			if _, raw := callControl(d, "GET", path, nil); bytes.Contains(raw, []byte(secret)) {
				t.Errorf("content shows in %s", path)
			}
		}
	}
}

func TestSharedClipboardTrustStopsAtOnce(t *testing.T) {
	a, b := sharing(t)
	mode := func(d, other *testDaemon, from, to string) {
		t.Helper()
		var v incomingPolicyView
		_, raw := callControl(d, "GET", "/v1/incoming/policy", nil)
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		post(t, d, "/v1/incoming/policy", map[string]string{"peer": other.status.Name, "fingerprint": other.status.Fingerprint, "revision": v.Revision, "expected_mode": from, "mode": to}, 200)
	}
	permission := func(d, other *testDaemon, allowed bool) {
		t.Helper()
		p := other.status
		p.Permissions = &Permissions{Files: true, Text: true, Clipboard: allowed}
		post(t, d, "/v1/peers", p, 200)
	}
	shareText(t, a, "while trusted")
	waitText(t, b, "while trusted")

	// Held content is withdrawn, and nothing more arrives, on either side.
	for i, step := range []struct{ stop, restore func() }{
		{func() { mode(b, a, "inherit", "manual") }, func() { mode(b, a, "manual", "inherit") }},
		{func() { permission(b, a, false) }, func() { permission(b, a, true) }},
		{func() { mode(a, b, "inherit", "manual") }, func() { mode(a, b, "manual", "inherit") }},
		{func() { permission(a, b, false) }, func() { permission(a, b, true) }},
	} {
		step.stop()
		n := arrived(t, b)
		shareText(t, a, fmt.Sprintf("while stopped %d", i))
		quiet(t, b)
		if i < 2 {
			if got := held(t, b); got.Text != "" || got.From != "" {
				t.Fatalf("step %d: still handed over %q", i, got.Text)
			}
			if got := shareGet(t, b, "POST", "/v1/clipboard/shared/take"); got.Text != "" || got.N != n {
				t.Fatalf("step %d: took %q", i, got.Text)
			}
		}
		step.restore()
		text := fmt.Sprintf("restored %d", i)
		shareText(t, a, text)
		waitText(t, b, text)
	}

	// Stopped while a copy is still on its way to a device that is away.
	for i, step := range []struct{ stop, restore func() }{
		{func() { mode(a, b, "inherit", "manual") }, func() { mode(a, b, "manual", "inherit") }},
		{func() { shareSwitch(t, a, false) }, func() { shareSwitch(t, a, true) }},
		{func() { shareSwitch(t, b, false) }, func() { shareSwitch(t, b, true) }},
	} {
		back := away(t, a, b)
		shareText(t, a, fmt.Sprintf("in flight %d", i))
		step.stop()
		n := arrived(t, b)
		back()
		time.Sleep(2500 * time.Millisecond)
		step.restore()
		time.Sleep(time.Second)
		// The third case may arrive once b is on again only if the sender never
		// heard b refuse; it must not have arrived while b was off.
		if i < 2 && arrived(t, b) != n {
			t.Fatalf("case %d: delivered after stopping", i)
		}
	}

	// Revoked: the held copy goes, and nothing is accepted from it again.
	shareText(t, a, "before revoke")
	waitText(t, b, "before revoke")
	post(t, b, "/v1/revoke", a.status, 200)
	if got := held(t, b); got.Text != "" {
		t.Fatalf("revoked device's copy still handed over: %q", got.Text)
	}
	shareText(t, a, "after revoke")
	quiet(t, b)
}

func TestSharedClipboardAwayDevice(t *testing.T) {
	a, b := sharing(t)
	back := away(t, a, b)
	shareText(t, a, "old one")
	shareText(t, a, "newest")
	quiet(t, b)
	back()
	waitText(t, b, "newest")
	if arrived(t, b) != 1 {
		t.Fatal("older copies were queued")
	}
}

func TestSharedClipboardTooOldIsDropped(t *testing.T) {
	before := sharedFresh
	sharedFresh = time.Second
	t.Cleanup(func() { sharedFresh = before })
	a, b := sharing(t)
	back := away(t, a, b)
	shareText(t, a, "stale")
	time.Sleep(1200 * time.Millisecond)
	back()
	quiet(t, b)
	if got := shareGet(t, b, "POST", "/v1/clipboard/shared/take"); got.Text != "" {
		t.Fatalf("took a stale copy: %q", got.Text)
	}
}

// After a computer sleeps the timer has not run out, but the copy is old.
func TestSharedClipboardAfterSleep(t *testing.T) {
	pin := strings.Repeat("b", 64)
	d := &daemon{dir: t.TempDir()}
	d.data.Peers = map[string]Peer{"B": {Name: "B", Address: "127.0.0.1:1", Fingerprint: pin}}
	item := sharedItem{order: 1, from: "me", at: sharedNow().Add(-time.Hour), kind: "text", data: []byte("x")}
	d.shared = sharedClipboard{loaded: true, on: true, item: item}
	cert, err := identity(canonicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	d.cert = cert
	if !d.sendShared(t.Context(), pin, item) {
		t.Fatal("still trying to send an hour-old copy")
	}
}

// A device that was not there for earlier copies counts behind. Its copy is
// still the newest one.
func TestSharedClipboardCountBehind(t *testing.T) {
	a, b := sharing(t)
	shareSwitch(t, b, false)
	for i := range 5 {
		shareText(t, a, fmt.Sprintf("unseen %d", i))
	}
	time.Sleep(1200 * time.Millisecond)
	shareSwitch(t, b, true)
	shareText(t, b, "newer on b")
	waitText(t, a, "newer on b")
}

// Whatever a device that was away still holds must not replace a newer copy,
// shared or not, even when it has counted further.
func TestSharedClipboardOlderNeverReplacesNewer(t *testing.T) {
	for _, kind := range []string{"text", "other"} {
		t.Run(kind, func(t *testing.T) {
			a, b := sharing(t)
			back := away(t, a, b)
			for i := range 5 {
				shareText(t, a, fmt.Sprintf("older %d", i))
			}
			time.Sleep(1200 * time.Millisecond)
			shareCopy(t, b, kind, "newer", nil)
			back()
			if kind == "text" {
				waitText(t, a, "newer")
				quiet(t, a, b)
				if arrived(t, b) != 0 {
					t.Fatal("an older copy replaced a newer one")
				}
			} else {
				time.Sleep(2500 * time.Millisecond)
				if arrived(t, b) != 0 || arrived(t, a) != 0 {
					t.Fatal("an older copy replaced a concealed one, or it was shared")
				}
			}
		})
	}
}

func TestSharedClipboardLockedScreen(t *testing.T) {
	a, b := sharing(t)
	lock := func(on bool) {
		post(t, a, "/v1/clipboard/shared/locked", map[string]bool{"locked": on}, 200)
	}
	back := away(t, a, b)
	shareText(t, a, "copied before locking")
	lock(true)
	back()
	quiet(t, b)
	if got := shareGet(t, b, "POST", "/v1/clipboard/shared/take"); got.Text != "" {
		t.Fatal("handed out from a locked device")
	}
	lock(false)
	waitText(t, b, "copied before locking")
	lock(true)
	shareText(t, a, "copied while locked")
	lock(false)
	quiet(t, b)
}

// A phone that was not open asks, and gets only what was copied on that device.
func TestSharedClipboardTake(t *testing.T) {
	a, b := sharing(t)
	c := startAlone(t, "C", "127.0.0.1:0")
	post(t, a, "/v1/peers", c.status, 200)
	post(t, c, "/v1/peers", a.status, 200)
	post(t, b, "/v1/peers", c.status, 200)
	post(t, c, "/v1/peers", b.status, 200)
	shareText(t, a, "from a") // c is off and refuses it
	waitText(t, b, "from a")
	time.Sleep(300 * time.Millisecond)
	shareSwitch(t, c, true)
	if got := shareGet(t, c, "POST", "/v1/clipboard/shared/take"); got.Text != "from a" || got.From != "A" {
		t.Fatalf("%+v", got)
	}
	n := arrived(t, c)
	if got := shareGet(t, c, "POST", "/v1/clipboard/shared/take"); got.Text != "from a" || got.N != n {
		t.Fatalf("asking again changed it: %+v", got)
	}
	// b only received it, so b has nothing of its own to hand out.
	post(t, c, "/v1/revoke", a.status, 200)
	if got := shareGet(t, c, "POST", "/v1/clipboard/shared/take"); got.Text != "" {
		t.Fatalf("passed on by b: %q", got.Text)
	}
}

type countedBody struct {
	io.Reader
	reads satomic.Int64
}

func (c *countedBody) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.reads.Add(int64(n))
	return n, err
}

func TestSharedClipboardPeerInput(t *testing.T) {
	a, b := sharing(t)
	cert, err := identity(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{ExpectContinueTimeout: 8 * time.Second,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, InsecureSkipVerify: true}}}
	send := func(kind, order, age string, body io.Reader, length int64) int {
		t.Helper()
		req, _ := http.NewRequest("POST", "https://"+b.status.Address+peerSharedClipboardPath, body)
		req.ContentLength = length
		req.Header.Set(sharedKindHeader, kind)
		req.Header.Set(sharedOrderHeader, order)
		req.Header.Set(sharedAgeHeader, age)
		req.Header.Set("Expect", "100-continue")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	text := func(kind, order, age, s string) int {
		return send(kind, order, age, strings.NewReader(s), int64(len(s)))
	}
	big := strings.Repeat("x", clipboard.SharedTextLimit+1)
	bomb := string(makePNGBombHeader(60000, 60000))
	for name, code := range map[string]int{
		"no kind":     text("", "1", "0", "x"),
		"files":       text("files", "1", "0", "x"),
		"order":       text("text", "-1", "0", "x"),
		"zero order":  text("text", "0", "0", "x"),
		"huge order":  text("text", strconv.FormatUint(1<<63, 10), "0", "x"),
		"age":         text("text", "1", "soon", "x"),
		"future":      text("text", "1", "-5000", "x"),
		"old":         text("text", "1", "9999999", "x"),
		"empty":       text("text", "1", "0", ""),
		"big":         text("text", "1", "0", big),
		"nul":         text("text", "1", "0", "a\x00b"),
		"not utf8":    text("text", "1", "0", "\xff\xfe"),
		"not picture": text("picture", "1", "0", "text"),
		"bomb":        text("picture", "1", "0", bomb),
	} {
		if code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if arrived(t, b) != 0 {
		t.Fatal("garbage was accepted")
	}

	// Switched off or not mine: refused before the content is even read.
	shareSwitch(t, b, false)
	body := &countedBody{Reader: strings.NewReader(big[:1<<19])}
	if code := send("text", "1", "0", body, 1<<19); code != 403 || body.reads.Load() != 0 {
		t.Fatalf("off: %d, %d bytes sent", code, body.reads.Load())
	}
	shareSwitch(t, b, true)

	// An unknown device gets nothing.
	other, err := identity(canonicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	client.CloseIdleConnections()
	client.Transport.(*http.Transport).TLSClientConfig.Certificates = []tls.Certificate{other}
	if code := text("text", "1", "0", "stranger"); code != 403 {
		t.Fatalf("stranger: %d", code)
	}
	if arrived(t, b) != 0 {
		t.Fatal("stranger accepted")
	}
}
