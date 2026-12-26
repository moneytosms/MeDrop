package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClipboard struct {
	mu       sync.Mutex
	n        uint64
	holds    clipCopy
	isLocked bool
	written  []string
}

func (f *fakeClipboard) copy(kind, data string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holds, f.n = clipCopy{kind: kind, data: []byte(data)}, f.n+1
}
func (f *fakeClipboard) changes() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}
func (f *fakeClipboard) read() clipCopy {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.holds
}
func (f *fakeClipboard) write(c clipCopy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holds, f.n = c, f.n+1
	f.written = append(f.written, string(c.data))
	return nil
}
func (f *fakeClipboard) locked() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.isLocked
}
func (f *fakeClipboard) close() {}
func (f *fakeClipboard) lock(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.isLocked = on
}
func (f *fakeClipboard) writes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.written)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

// stubEngine answers the local calls the watcher makes.
type stubEngine struct {
	mu      sync.Mutex
	on      bool
	n       int64
	item    sharedIncoming
	posts   []string
	changed chan struct{}
}

func (s *stubEngine) update(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
	close(s.changed)
	s.changed = make(chan struct{})
}
func (s *stubEngine) deliver(kind, text string) {
	s.update(func() { s.n++; s.item = sharedIncoming{Kind: kind, Text: text} })
}
func (s *stubEngine) copies() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.posts)
}

func (s *stubEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/clipboard/shared":
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"on": s.on})
	case "POST /v1/clipboard/shared/copy", "POST /v1/clipboard/shared/locked":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.posts = append(s.posts, string(raw))
	case "GET /v1/clipboard/shared/next":
		after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		if err != nil {
			after = -1
		}
		s.mu.Lock()
		for s.on && s.n == after {
			changed := s.changed
			s.mu.Unlock()
			select {
			case <-changed:
			case <-r.Context().Done():
				return
			}
			s.mu.Lock()
		}
		out := sharedIncoming{On: s.on, N: s.n}
		if after >= 0 && s.n > after {
			out = s.item
			out.On, out.N = s.on, s.n
		}
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(out)
	default:
		http.NotFound(w, r)
	}
}

func watching(t *testing.T, a *App, clip *fakeClipboard) (opened func() int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	count := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.shareClipboard(ctx, func() (systemClipboard, error) {
			mu.Lock()
			defer mu.Unlock()
			count++
			return clip, nil
		})
	}()
	t.Cleanup(func() { cancel(); <-done })
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return count
	}
}

func TestSharedClipboardWatcher(t *testing.T) {
	engine := &stubEngine{changed: make(chan struct{})}
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "token"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	clip := &fakeClipboard{}
	clip.copy("text", "copied before switching on")
	opened := watching(t, &App{state: state}, clip)
	time.Sleep(3 * sharedTick)
	if opened() != 0 {
		t.Fatal("touched the clipboard while off")
	}
	engine.update(func() { engine.on = true })
	eventually(t, "open", func() bool { return opened() == 1 })
	eventually(t, "lock report", func() bool { return len(engine.copies()) == 1 })
	time.Sleep(3 * sharedTick)
	sent := func(want ...string) {
		t.Helper()
		all := append([]string{`{"locked":false}`}, want...)
		eventually(t, strings.Join(want, " "), func() bool { return len(engine.copies()) >= len(all) })
		time.Sleep(3 * sharedTick)
		if got := engine.copies(); !slices.Equal(got, all) {
			t.Fatalf("sent %q, want %q", got, all)
		}
	}

	clip.copy("text", "mine")
	sent(`{"kind":"text","text":"mine"}`)
	clip.copy("", "") // cleared: not a copy
	sent(`{"kind":"text","text":"mine"}`)
	clip.copy("text", "mine") // copied again on purpose: sent again
	sent(`{"kind":"text","text":"mine"}`, `{"kind":"text","text":"mine"}`)

	engine.deliver("text", "theirs")
	eventually(t, "written", func() bool { return slices.Equal(clip.writes(), []string{"theirs"}) })
	clip.copy("text", "theirs") // the system saying it again
	time.Sleep(3 * sharedTick)
	engine.deliver("text", "theirs") // the same content, numbered again
	time.Sleep(3 * sharedTick)
	if len(clip.writes()) != 1 {
		t.Fatalf("wrote the same content twice: %q", clip.writes())
	}
	sent(`{"kind":"text","text":"mine"}`, `{"kind":"text","text":"mine"}`)

	// Copied here as something arrives: what was copied here stays.
	clip.copy("other", "")
	engine.deliver("text", "late")
	eventually(t, "report", func() bool { return len(engine.copies()) == 4 })
	time.Sleep(3 * sharedTick)
	if len(clip.writes()) != 1 {
		t.Fatalf("overwrote a fresh copy: %q", clip.writes())
	}

	clip.lock(true)
	eventually(t, "lock", func() bool { return len(engine.copies()) == 5 })
	clip.copy("text", "typed at a locked screen")
	eventually(t, "locked copy", func() bool { return len(engine.copies()) == 6 })
	clip.lock(false)
	sent(`{"kind":"text","text":"mine"}`, `{"kind":"text","text":"mine"}`, `{"kind":"other"}`, `{"locked":true}`, `{"kind":"other"}`, `{"locked":false}`)

	engine.update(func() { engine.on = false })
	time.Sleep(3 * sharedTick)
	before := len(engine.copies())
	clip.copy("text", "after off")
	time.Sleep(3 * sharedTick)
	if len(engine.copies()) != before {
		t.Fatal("still watching after off")
	}
}

// Real engines, fake clipboards. Build one with:
// go build -o /tmp/shared ./cmd/shared
func TestSharedClipboardLive(t *testing.T) {
	daemon := os.Getenv("DEVICE_SHARE_TEST_DAEMON")
	if daemon == "" {
		t.Skip("provide DEVICE_SHARE_TEST_DAEMON to run the three-device clipboard check")
	}
	t.Setenv("DEVICE_SHARE_IDENTITY_BACKEND", "file")
	type device struct {
		app  *App
		clip *fakeClipboard
		self map[string]any
	}
	start := func(name string) device {
		t.Helper()
		state := filepath.Join(t.TempDir(), "state")
		reserved, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := reserved.Addr().String()
		reserved.Close()
		cmd := exec.Command(daemon, "--state", state, "--listen", address, "--name", name)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		d := device{app: &App{state: state}, clip: &fakeClipboard{}}
		eventually(t, "engine "+name, func() bool {
			return d.app.request(context.Background(), http.MethodGet, "status", nil, &d.self) == nil
		})
		return d
	}
	a, b, c := start("A"), start("B"), start("C")
	all := []device{a, b, c}
	for _, d := range all {
		for _, other := range all {
			if d.app != other.app {
				peer := map[string]any{"name": other.self["name"], "address": other.self["address"], "fingerprint": other.self["fingerprint"]}
				if err := d.app.request(context.Background(), http.MethodPost, "peers", peer, nil); err != nil {
					t.Fatal(err)
				}
			}
		}
		clipboardReady = func() error { return nil } // never the real clipboard
		if err := d.app.SetSharedClipboard(true); err != nil {
			t.Fatal(err)
		}
		watching(t, d.app, d.clip)
	}
	time.Sleep(time.Second)
	holds := func(want string, devices ...device) {
		t.Helper()
		eventually(t, "holding "+want[:min(len(want), 40)], func() bool {
			for _, d := range devices {
				if string(d.clip.read().data) != want {
					return false
				}
			}
			return true
		})
	}
	count := func() (n int) {
		for _, d := range all {
			n += len(d.clip.writes())
		}
		return n
	}
	settled := func(want int) {
		t.Helper()
		time.Sleep(2 * time.Second)
		if got := count(); got != want {
			t.Fatalf("%d writes, want %d: %q %q %q", got, want, a.clip.writes(), b.clip.writes(), c.clip.writes())
		}
	}

	begun := time.Now()
	a.clip.copy("text", "from a")
	holds("from a", b, c)
	if took := time.Since(begun); took > time.Second {
		t.Fatalf("took %s", took)
	}
	settled(2) // nothing went back or round

	big := strings.Repeat("long \u00e9 ", sharedTextLimit/8)
	b.clip.copy("text", big)
	holds(big, a, c)
	picture := testPicture(t, 300, 200)
	c.clip.copy("picture", string(picture))
	holds(string(picture), a, b)
	if a.clip.read().kind != "picture" {
		t.Fatal("picture arrived as something else")
	}
	settled(6)

	a.clip.copy("other", "")
	a.clip.copy("text", strings.Repeat("x", sharedTextLimit+1))
	settled(6)

	var wg sync.WaitGroup
	for i, d := range all {
		wg.Go(func() { d.clip.copy("text", "at once "+strconv.Itoa(i)) })
	}
	wg.Wait()
	eventually(t, "agreement", func() bool {
		x := string(a.clip.read().data)
		return strings.HasPrefix(x, "at once") && string(b.clip.read().data) == x && string(c.clip.read().data) == x
	})

	time.Sleep(2 * time.Second)
	n := count()
	if err := b.app.SetSharedClipboard(false); err != nil {
		t.Fatal(err)
	}
	a.clip.copy("text", "b is off")
	holds("b is off", c)
	settled(n + 1)
}

func testPicture(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), uint8(x * y), 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestSharedClipboardBitmaps(t *testing.T) {
	// 3x2 keeps the 24 bit rows padded and tells top from bottom.
	source := testPicture(t, 3, 2)
	dib, err := pngToDIB(source)
	if err != nil {
		t.Fatal(err)
	}
	same := func(raw []byte) {
		t.Helper()
		got, err := dibToPNG(raw)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := png.Decode(bytes.NewReader(source))
		img, err := png.Decode(bytes.NewReader(got))
		if err != nil || img.Bounds() != want.Bounds() {
			t.Fatal("size changed", err)
		}
		for y := range 2 {
			for x := range 3 {
				if color.NRGBAModel.Convert(img.At(x, y)) != color.NRGBAModel.Convert(want.At(x, y)) {
					t.Fatalf("pixel %d,%d: %v want %v", x, y, img.At(x, y), want.At(x, y))
				}
			}
		}
	}
	same(dib)
	// 24 bit, top down, as some programs write it.
	le := binary.LittleEndian
	small := make([]byte, 40+12*2)
	copy(small, dib[:40])
	le.PutUint32(small[8:], uint32(0xfffffffe))
	le.PutUint16(small[14:], 24)
	for y := range 2 {
		for x := range 3 {
			copy(small[40+12*y+3*x:40+12*y+3*x+3], dib[40+12*(1-y)+4*x:])
		}
	}
	same(small)

	broken := func(change func([]byte) []byte) []byte { return change(slices.Clone(dib)) }
	for name, raw := range map[string][]byte{
		"empty":     nil,
		"truncated": dib[:len(dib)-1],
		"header":    broken(func(b []byte) []byte { le.PutUint32(b, 1<<31); return b }),
		"huge":      broken(func(b []byte) []byte { le.PutUint32(b[4:], 1<<30); return b }),
		"tall":      broken(func(b []byte) []byte { le.PutUint32(b[8:], 0x80000000); return b }),
		"palette":   broken(func(b []byte) []byte { le.PutUint32(b[32:], 1<<30); return b }),
		"depth":     broken(func(b []byte) []byte { le.PutUint16(b[14:], 8); return b }),
		"packed":    broken(func(b []byte) []byte { le.PutUint32(b[16:], 1); return b }),
	} {
		if _, err := dibToPNG(raw); err == nil {
			t.Error("accepted", name)
		}
	}
	if _, err := pngToDIB([]byte("no")); err == nil {
		t.Error("accepted text")
	}
}

func TestSharedClipboardLinuxTools(t *testing.T) {
	offered := map[string]string{}
	var wrote []string
	run := func(stdin []byte, limit int, name string, args ...string) ([]byte, error) {
		if stdin != nil {
			wrote = append(wrote, name+" "+strings.Join(args, " "))
			return nil, nil
		}
		if last := args[len(args)-1]; last == "--list-types" || last == "TARGETS" {
			var types []string
			for k := range offered {
				types = append(types, k)
			}
			slices.Sort(types)
			return []byte(strings.Join(types, "\n")), nil
		}
		data, ok := offered[args[len(args)-1]]
		if !ok {
			return nil, errors.New("not offered")
		}
		if len(data) > limit {
			return nil, errClipTooLarge
		}
		return []byte(data), nil
	}
	for _, wayland := range []bool{true, false} {
		tool := &toolClipboard{wayland: wayland, run: run}
		for _, test := range []struct {
			offer      map[string]string
			kind, data string
		}{
			{map[string]string{}, "", ""},
			{map[string]string{"text/plain": "plain", "UTF8_STRING": "utf8", "image/png": "p"}, "text", "utf8"},
			{map[string]string{"image/png": "png", "text/html": "<img>"}, "picture", "png"},
			{map[string]string{"text/plain": "secret", "x-kde-passwordManagerHint": "secret"}, "other", ""},
			{map[string]string{"text/uri-list": "file:///etc/passwd", "text/plain": "/etc/passwd"}, "other", ""},
			{map[string]string{"x-special/gnome-copied-files": "copy", "text/plain": "name"}, "other", ""},
			{map[string]string{"text/uri-list": "https://example.com", "text/plain": "https://example.com"}, "text", "https://example.com"},
			{map[string]string{"text/plain": strings.Repeat("x", sharedTextLimit+1)}, "other", ""},
			{map[string]string{"image/png": strings.Repeat("x", sharedPictureLimit+1)}, "other", ""},
			{map[string]string{"application/octet-stream": "x"}, "other", ""},
		} {
			offered = test.offer
			if got := tool.read(); got.kind != test.kind || string(got.data) != test.data {
				t.Errorf("wayland %v, %.80v: %q %.20q", wayland, test.offer, got.kind, got.data)
			}
		}
		wrote = nil
		_ = tool.write(clipCopy{"text", []byte("x")})
		_ = tool.write(clipCopy{"picture", []byte("x")})
		if len(wrote) != 2 || !strings.Contains(wrote[1], "image/png") {
			t.Fatal(wrote)
		}
	}
	// X11 counts a change when the owner or what it offers changes, also when
	// the owner cannot say when it took the clipboard.
	tool := &toolClipboard{run: run}
	offered = map[string]string{"TIMESTAMP": "1", "UTF8_STRING": "a"}
	first := tool.changes()
	if tool.changes() != first {
		t.Fatal("counted no change")
	}
	offered["TIMESTAMP"] = "2"
	if tool.changes() != first+1 {
		t.Fatal("missed a new owner")
	}
	offered = map[string]string{"UTF8_STRING": "b"}
	second := tool.changes()
	offered = map[string]string{"UTF8_STRING": "c"}
	if tool.changes() != second+1 {
		t.Fatal("missed new content")
	}
}
