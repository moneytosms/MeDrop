package guest

// The page in a real browser. Set BROWSER to a Chromium (the Playwright
// headless shell will do); SHOTS to a folder keeps screenshots of each state.

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

const (
	androidAgent = "Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Mobile Safari/537.36"
	iphoneAgent  = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"
)

type tab struct {
	t      *testing.T
	ws     *websocket.Conn
	id     int
	errors []string
}

func startBrowser(t *testing.T) *tab {
	t.Helper()
	binary := os.Getenv("BROWSER")
	// BROWSER is often set to whatever opens links; only a Chromium will do.
	if base := strings.ToLower(filepath.Base(binary)); !strings.Contains(base, "chrom") && !strings.Contains(base, "headless") {
		t.Skip("set BROWSER to a Chromium to run the page in it")
	}
	profile := t.TempDir()
	cmd := exec.Command(binary, "--headless", "--disable-gpu", "--no-first-run", "--disable-background-networking",
		"--user-data-dir="+profile, "--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1", "about:blank")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		time.Sleep(200 * time.Millisecond) // let helpers let go of the profile
	})
	var port string
	for deadline := time.Now().Add(20 * time.Second); port == ""; time.Sleep(50 * time.Millisecond) {
		if raw, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort")); err == nil {
			port, _, _ = strings.Cut(string(raw), "\n")
		}
		if time.Now().After(deadline) {
			t.Fatal("browser did not start")
		}
	}
	req, _ := http.NewRequest("PUT", "http://127.0.0.1:"+port+"/json/new?about:blank", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var target struct {
		URL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(res.Body).Decode(&target); err != nil {
		t.Fatal(err)
	}
	ws, err := websocket.Dial(target.URL, "", "http://127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	b := &tab{t: t, ws: ws}
	for _, domain := range []string{"Page.enable", "Runtime.enable", "Log.enable", "DOM.enable"} {
		b.send(domain, nil)
	}
	b.send("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 2, "mobile": true})
	b.look("light")
	return b
}

func (b *tab) send(method string, params any) json.RawMessage {
	b.t.Helper()
	b.id++
	if params == nil {
		params = map[string]any{}
	}
	if err := websocket.JSON.Send(b.ws, map[string]any{"id": b.id, "method": method, "params": params}); err != nil {
		b.t.Fatal(err)
	}
	_ = b.ws.SetReadDeadline(time.Now().Add(30 * time.Second))
	for {
		var m struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := websocket.JSON.Receive(b.ws, &m); err != nil {
			b.t.Fatal(method, err)
		}
		// A broken script or anything the content policy stopped fails the run.
		if m.Method == "Runtime.exceptionThrown" || m.Method == "Log.entryAdded" && bytes.Contains(m.Params, []byte("Content Security Policy")) {
			b.errors = append(b.errors, string(m.Params))
		}
		if m.ID == b.id {
			if m.Error != nil {
				b.t.Fatal(method, string(m.Error))
			}
			return m.Result
		}
	}
}

func (b *tab) eval(js string) string {
	b.t.Helper()
	var v struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(b.send("Runtime.evaluate", map[string]any{"expression": js, "returnByValue": true, "userGesture": true}), &v)
	return fmt.Sprint(v.Result.Value)
}

func (b *tab) until(js string) {
	b.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); b.eval(js) != "true"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			b.t.Fatalf("never true: %s\n%s\n%v", js, b.eval("document.body.innerText"), b.errors)
		}
	}
}

func (b *tab) sees(text string) {
	b.t.Helper()
	quoted, _ := json.Marshal(text)
	b.until("document.body.innerText.includes(" + string(quoted) + ")")
}

func (b *tab) click(id string) { b.eval("document.getElementById('" + id + "').click()") }

func (b *tab) look(scheme string) {
	b.send("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
		{"name": "prefers-color-scheme", "value": scheme}, {"name": "prefers-reduced-motion", "value": "reduce"}}})
}

func (b *tab) shot(name string) {
	b.t.Helper()
	dir := os.Getenv("SHOTS")
	if dir == "" {
		return
	}
	for _, scheme := range []string{"light", "dark"} {
		b.look(scheme)
		time.Sleep(120 * time.Millisecond)
		var v struct {
			Data []byte `json:"data"`
		}
		_ = json.Unmarshal(b.send("Page.captureScreenshot", nil), &v)
		if err := os.WriteFile(filepath.Join(dir, name+"-"+scheme+".png"), v.Data, 0644); err != nil {
			b.t.Fatal(err)
		}
	}
	b.look("light")
}

// open loads a page as a new phone would.
func (b *tab) open(s *Server, agent string) {
	b.t.Helper()
	b.send("Emulation.setUserAgentOverride", map[string]any{"userAgent": agent})
	b.send("Page.navigate", map[string]any{"url": s.URL()})
	b.until("document.readyState === 'complete' && (!document.getElementById('app').hidden || !document.getElementById('notice').hidden)")
}

func (b *tab) pick(paths ...string) {
	b.t.Helper()
	var doc struct {
		Root struct {
			NodeID int `json:"nodeId"`
		} `json:"root"`
	}
	_ = json.Unmarshal(b.send("DOM.getDocument", nil), &doc)
	var node struct {
		NodeID int `json:"nodeId"`
	}
	_ = json.Unmarshal(b.send("DOM.querySelector", map[string]any{"nodeId": doc.Root.NodeID, "selector": "#pick"}), &node)
	b.send("DOM.setFileInputFiles", map[string]any{"nodeId": node.NodeID, "files": paths})
}

func picture(t *testing.T, name string, tint uint8) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for y := range 480 {
		for x := range 640 {
			img.Set(x, y, color.RGBA{uint8(x/4) + tint, uint8(y / 2), 180 - tint/2, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return write(t, name, buf.Bytes())
}

func TestPageInABrowser(t *testing.T) {
	b := startBrowser(t)
	downloads := t.TempDir()
	b.send("Page.setDownloadBehavior", map[string]any{"behavior": "allow", "downloadPath": downloads})

	big := pattern(5*chunkSize + 123)
	contents := map[string][]byte{"Holiday video.mp4": big, "notes.txt": nil, "Ticket to Kochi.pdf": pattern(48_213)}
	var paths []string
	photo := picture(t, "Beach.jpg", 20)
	for _, name := range []string{"Holiday video.mp4", "Ticket to Kochi.pdf", "notes.txt"} {
		paths = append(paths, write(t, name, contents[name]))
	}
	contents["Beach.jpg"], _ = os.ReadFile(photo)
	paths = append([]string{photo}, paths...)
	preview := func(p string) []byte {
		if !strings.HasSuffix(p, ".jpg") {
			return nil
		}
		raw, _ := os.ReadFile(p)
		return raw[:min(len(raw), maxPreview)]
	}

	receiver := newFake()
	open := func(files []string) *Server {
		s := open1(t, Options{Computer: "Asha’s MacBook", Files: files, Receive: receiver, Preview: preview})
		return s
	}

	// Download, held half way for its picture, then checked byte for byte.
	s := open(paths)
	release := make(chan struct{})
	var gets atomic.Int32
	s.tamper = func(op string, _ []byte) {
		// Pieces are asked for three at a time. The fifth request is always
		// the video's fourth piece, sent only once its first one arrived.
		if op == "get" && gets.Add(1) == 5 {
			<-release
		}
	}
	b.open(s, androidAgent)
	b.sees("Asha’s MacBook")
	b.sees("4 files")
	b.shot("01-files")
	b.click("get")
	b.until("document.getElementById('get').classList.contains('busy') && document.getElementById('get').textContent !== '0%'")
	b.shot("02-downloading")
	close(release)
	b.sees("All done")
	b.shot("03-downloaded")
	for name, want := range contents {
		var got []byte
		var err error
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			got, err = os.ReadFile(filepath.Join(downloads, name))
			if err == nil && sha256.Sum256(got) == sha256.Sum256(want) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("download of %q: %d of %d bytes, %v", name, len(got), len(want), err)
			}
		}
	}

	// Send: wait for Accept, watch it move, arrive whole.
	source := pattern(3*chunkSize + 9)
	sendPaths := []string{write(t, "Phone video.mov", source), write(t, "empty.log", nil), write(t, "naïve “photo” #2.heic", []byte("heic"))}
	hold := make(chan struct{})
	receiver.set(func() { receiver.state = "waiting" })
	b.pick(sendPaths...)
	b.sees("Accept on Asha’s MacBook")
	b.shot("04-waiting")
	receiver.set(func() { receiver.state, receiver.hold = "accepted", hold })
	b.sees("Sending · 0%")
	b.shot("05-sending")
	close(hold)
	receiver.set(func() { receiver.hold = nil })
	b.until("document.getElementById('card').dataset.state === 'done'")
	b.shot("06-sent")
	for i, path := range sendPaths {
		want, _ := os.ReadFile(path)
		if got := receiver.read(i); sha256.Sum256(got) != sha256.Sum256(want) {
			t.Fatalf("upload %d: %d of %d bytes", i, len(got), len(want))
		}
	}
	if receiver.phone != "Android phone" || receiver.offered[2].Name != "naïve “photo” #2.heic" {
		t.Fatalf("%q %+v", receiver.phone, receiver.offered)
	}

	// Declined, cancelled and failed uploads.
	reload := func() {
		b.send("Page.reload", nil)
		b.until("!!document.getElementById('app') && !document.getElementById('app').hidden && document.getElementById('card').hidden")
	}
	reload()
	receiver.set(func() { receiver.state, receiver.got = "declined", map[int][]byte{} })
	b.pick(sendPaths...)
	b.sees("didn’t accept")
	b.shot("07-declined")
	b.click("cardButton")
	b.until("document.getElementById('card').hidden")

	held := make(chan struct{})
	receiver.set(func() { receiver.state, receiver.hold = "accepted", held })
	aborted := func() int { receiver.mu.Lock(); defer receiver.mu.Unlock(); return receiver.aborted }
	before := aborted()
	time.Sleep(50 * time.Millisecond)
	b.pick(sendPaths[0])
	b.sees("Sending")
	b.click("cardButton") // Cancel
	b.until("document.getElementById('card').hidden")
	close(held)
	receiver.set(func() { receiver.hold = nil })
	for deadline := time.Now().Add(10 * time.Second); aborted() == before; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("cancel did not reach the computer")
		}
	}
	if receiver.read(0) != nil {
		t.Fatal("a cancelled file was kept")
	}

	receiver.set(func() { receiver.broken = true })
	b.pick(sendPaths[0])
	b.sees("Didn’t send")
	b.shot("08-failed")
	receiver.set(func() { receiver.broken = false })
	b.click("cardButton") // Try again
	b.until("document.getElementById('card').dataset.state === 'done'")
	if sha256.Sum256(receiver.read(0)) != sha256.Sum256(source) {
		t.Fatal("retry did not deliver")
	}

	// A piece altered on the way, and a file changed after it was offered.
	s = open(paths[1:3])
	var alter atomic.Bool
	alter.Store(true)
	s.tamper = func(op string, out []byte) {
		if op == "get" && alter.Load() {
			out[len(out)-1] ^= 1
		}
	}
	b.open(s, androidAgent)
	b.eval("window.saved = 0; HTMLAnchorElement.prototype.click = () => window.saved++")
	b.click("get")
	b.sees("Didn’t arrive intact")
	if b.eval("window.saved") != "0" {
		t.Fatal("an altered file was saved")
	}
	b.shot("09-altered")
	alter.Store(false)
	if err := os.Remove(paths[1]); err != nil {
		t.Fatal(err)
	}
	b.click("get") // Try again
	b.sees("Changed on the computer")
	b.until("window.saved === 1") // the other one still arrives
	b.shot("10-changed")

	// Receive only, then the page states that end things.
	s = open(nil)
	b.open(s, androidAgent)
	b.sees("Send files")
	b.shot("11-receive-only")
	b.eval("localStorage.clear()")
	b.send("Page.reload", nil)
	b.sees("already in use")
	b.shot("12-in-use")
	b.send("Page.navigate", map[string]any{"url": strings.Split(s.URL(), "#")[0] + "#" + base64.RawURLEncoding.EncodeToString(make([]byte, keySize))})
	b.sees("This link doesn’t work")
	b.shot("13-wrong-code")

	s = open(paths[:1])
	b.open(s, androidAgent)
	s.Close()
	b.click("get")
	b.sees("Can’t reach the other device")
	b.shot("14-closed")

	// Closed once everything has arrived is how it should end.
	s = open(paths[:1])
	b.open(s, androidAgent)
	b.click("get")
	b.sees("All done")
	s.Close()
	b.until("document.getElementById('cardButton').hidden")
	b.sees("All done")

	// iPhone holds a download in memory, so very large files are refused there.
	huge := write(t, "Raw footage.mov", nil)
	if err := os.Truncate(huge, 1<<30); err != nil {
		t.Fatal(err)
	}
	s = open([]string{huge, paths[0]})
	b.open(s, iphoneAgent)
	b.sees("Too big for this browser")
	b.shot("15-iphone-too-big")
	b.open(open([]string{huge}), iphoneAgent)
	b.until("document.getElementById('get').disabled")

	if len(b.errors) != 0 {
		t.Fatal(b.errors)
	}
}

// Trying again after one file failed does not save the others a second time.
func TestTryAgainSavesNothingTwice(t *testing.T) {
	b := startBrowser(t)
	gone := write(t, "gone.txt", []byte("gone"))
	b.open(open1(t, Options{Computer: "Pixel", Files: []string{write(t, "kept.txt", []byte("kept")), gone}}), androidAgent)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	b.eval("window.saved = 0; HTMLAnchorElement.prototype.click = () => window.saved++")
	b.click("get")
	b.sees("Changed on the computer")
	b.until("window.saved === 1 && !document.getElementById('get').disabled")
	b.click("get")
	b.until("!document.getElementById('get').disabled")
	if got := b.eval("window.saved"); got != "1" {
		t.Fatal("saved", got)
	}
}

// Files added while the page is open appear on it, and Android gets the link to
// the app while an iPhone does not.
func TestAddedFilesAppearOnAnOpenPage(t *testing.T) {
	b := startBrowser(t)
	s := open1(t, Options{Shared: true, Computer: "Pixel"})
	b.open(s, "Mozilla/5.0 (Linux; Android 14) Mobile")
	b.sees("Ready for your files")
	b.until("!document.getElementById('getapp').hidden && document.getElementById('get').hidden")
	if err := s.Add([]string{write(t, "later.txt", []byte("later"))}); err != nil {
		t.Fatal(err)
	}
	b.sees("later.txt")
	b.until("!document.getElementById('get').hidden && !document.getElementById('get').disabled")
	b.shot("added")
	b.click("get")
	b.sees("Downloaded")
	if err := s.Add([]string{write(t, "second.txt", []byte("second"))}); err != nil {
		t.Fatal(err)
	}
	b.sees("second.txt")
	b.sees("Download all")

	b.send("Page.navigate", map[string]any{"url": "about:blank"})
	b.until("location.href === 'about:blank'")
	b.open(s, "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)")
	b.sees("second.txt")
	b.until("document.getElementById('getapp').hidden")
	b.eval("HTMLAnchorElement.prototype.click = () => {}")
	b.click("get")
	b.sees("in the Files app, under Downloads")
	b.shot("iphone-done")
	if len(b.errors) > 0 {
		t.Fatal(b.errors)
	}
}

// A phone that locks or changes apps drops the line. Answers are thrown away
// after the computer took the request, which is the worst case.
func TestADroppedLineIsPickedUpAgain(t *testing.T) {
	b := startBrowser(t)
	receiver := newFake()
	contents := pattern(3*chunkSize + 5)
	s := open1(t, Options{Computer: "Pixel", Receive: receiver, Files: []string{write(t, "down.bin", contents)}})
	b.open(s, androidAgent)
	const lose = `window.real = window.real || window.fetch; window.asked = 0;
		window.fetch = (...a) => window.real(...a).then(r => { if (++window.asked % 3 === 2) throw new TypeError('lost'); return r; })`
	b.eval("window.saved = 0; HTMLAnchorElement.prototype.click = () => window.saved++")
	b.eval(lose)
	b.click("get")
	b.sees("All done")
	b.until("window.saved === 1")

	source := pattern(4*chunkSize + 9)
	receiver.set(func() { receiver.state = "waiting" })
	b.eval("window.fetch = window.real")
	b.pick(write(t, "up.bin", source), write(t, "last.txt", []byte("last")))
	b.sees("Accept on Pixel")
	b.eval(lose)
	receiver.set(func() { receiver.state = "accepted" })
	b.until("document.getElementById('card').dataset.state === 'done'")
	if sha256.Sum256(receiver.read(0)) != sha256.Sum256(source) || string(receiver.read(1)) != "last" {
		t.Fatalf("%d bytes, %q", len(receiver.read(0)), receiver.read(1))
	}
	if len(b.errors) != 0 {
		t.Fatal(b.errors)
	}
}
