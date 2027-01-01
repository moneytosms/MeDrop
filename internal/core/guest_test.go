package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	atomics "sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/client"
	"deviceshare/internal/guest"
)

// guestNetwork makes loopback stand in for Wi-Fi; setting the result takes it away.
func guestNetwork(t *testing.T) *atomics.Bool {
	t.Helper()
	gone := &atomics.Bool{}
	old := localNetworks
	localNetworks = func() ([]localNetwork, error) {
		if gone.Load() {
			return nil, nil
		}
		return []localNetwork{{Kind: "lan", Interface: "test0", Address: "127.0.0.1"}}, nil
	}
	t.Cleanup(func() { localNetworks = old })
	return gone
}

type testPhone struct {
	t      *testing.T
	base   string
	client *guest.Client
	last   []byte
}

func openGuestPage(t *testing.T, d *testDaemon, paths ...string) *guestView {
	t.Helper()
	var v guestView
	if err := json.Unmarshal(post(t, d, "/v1/guest", map[string]any{"paths": paths}, 200), &v); err != nil || v.URL == "" {
		t.Fatalf("%v %+v", err, v)
	}
	return &v
}

func newTestPhone(t *testing.T, link string) *testPhone {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	c, err := guest.NewClient(u.Fragment, strings.Repeat("ab", 16))
	if err != nil {
		t.Fatal(err)
	}
	p := &testPhone{t: t, base: "http://" + u.Host, client: c}
	if r := p.call(guest.Request{Op: "hello"}, nil); r.Error != "" {
		t.Fatal(r.Error)
	}
	return p
}

func (p *testPhone) post(body []byte) (int, []byte) {
	p.t.Helper()
	req, err := http.NewRequest("POST", p.base+"/api", bytes.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)")
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return 0, nil
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func (p *testPhone) call(q guest.Request, data []byte) guest.Reply {
	p.t.Helper()
	body, err := p.client.Seal(q, data)
	if err != nil {
		p.t.Fatal(err)
	}
	p.last = body
	code, out := p.post(body)
	if code != 200 {
		p.t.Fatalf("%s: %d %s", q.Op, code, out)
	}
	r, _, err := p.client.Open(out)
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}

// offer asks to send files, waiting out the pause between two questions.
func (p *testPhone) offer(files ...guest.File) guest.Reply {
	p.t.Helper()
	for {
		r := p.call(guest.Request{Op: "offer", Files: files}, nil)
		if r.Error != "busy" {
			return r
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (p *testPhone) send(upload string, file int, data []byte) guest.Reply {
	p.t.Helper()
	const chunk = 1 << 20
	for offset := 0; ; offset += chunk {
		end := min(offset+chunk, len(data))
		r := p.call(guest.Request{Op: "put", Upload: upload, File: file, Offset: int64(offset)}, data[offset:end])
		if r.Error != "" || end == len(data) {
			return r
		}
	}
}

func answerGuest(t *testing.T, d *testDaemon, action string) incomingNotice {
	t.Helper()
	rows := controlJSON[[]incomingNotice](t, d, "/v1/incoming")
	if len(rows) != 1 {
		t.Fatalf("want one question, got %+v", rows)
	}
	post(t, d, "/v1/incoming/decision", map[string]string{"id": rows[0].ID, "action": action}, 200)
	return rows[0]
}

func noGuestPartials(t *testing.T, d *testDaemon) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(d.dir, ".partial", "guest-*"))
	if err != nil || len(left) != 0 {
		t.Fatalf("staged files left: %v %v", left, err)
	}
}

func TestGuestUploadWaitsForAcceptAndLandsInTheInbox(t *testing.T) {
	guestNetwork(t)
	d := startAlone(t, "Desk", "127.0.0.1:0")
	p := newTestPhone(t, openGuestPage(t, d).URL)
	big := bytes.Repeat([]byte("0123456789abcdef"), 150_000) // three pieces
	files := []guest.File{{Name: "image.jpg", Size: int64(len(big))}, {Name: "../../e:v‮il.sh", Size: 3}, {Name: "empty.txt", Size: 0}}
	offer := p.offer(files...)
	if offer.State != "waiting" {
		t.Fatalf("%+v", offer)
	}
	if r := p.call(guest.Request{Op: "put", Upload: offer.Upload}, big[:10]); r.Error != "waiting" {
		t.Fatalf("bytes taken before Accept: %+v", r)
	}
	noGuestPartials(t, d)
	// The terminal app and the tray read the same question.
	rows, err := client.ListIncoming(context.Background(), d.dir)
	if err != nil || len(rows) != 1 || rows[0].Peer != "iPhone" {
		t.Fatalf("%v %+v", err, rows)
	}
	home := controlJSON[homeView](t, d, "/v1/home")
	if len(home.Incoming) != 1 || home.Incoming[0].Peer != "iPhone" || home.Incoming[0].Files != 3 || home.Incoming[0].Bytes != int64(len(big))+3 {
		t.Fatalf("%+v", home.Incoming)
	}
	if home.Guest == nil || !home.Guest.Visited {
		t.Fatalf("%+v", home.Guest)
	}
	answerGuest(t, d, "approve")
	if r := p.call(guest.Request{Op: "state", Upload: offer.Upload}, nil); r.State != "accepted" {
		t.Fatalf("%+v", r)
	}
	for i, data := range [][]byte{big, []byte("rm!"), nil} {
		r := p.send(offer.Upload, i, data)
		if r.Error != "" || (i == 2) != (r.State == "done") {
			t.Fatalf("file %d: %+v", i, r)
		}
	}
	items := controlJSON[[]Item](t, d, "/v1/inbox")
	if len(items) != 3 {
		t.Fatalf("%+v", items)
	}
	for i, data := range [][]byte{big, []byte("rm!"), nil} {
		it := items[i]
		got, err := os.ReadFile(filepath.Join(d.dir, it.Path))
		sum := sha256.Sum256(data)
		if err != nil || !bytes.Equal(got, data) || it.Digest != hex.EncodeToString(sum[:]) || it.Sender != "iPhone" || !validInboxTransferKey(it.TransferKey) {
			t.Fatalf("file %d: %v %+v", i, err, it)
		}
		info, _ := os.Stat(filepath.Join(d.dir, it.Path))
		if info.Mode().Perm()&0111 != 0 || !safeName(filepath.Base(it.Path)) || !strings.HasPrefix(it.Path, "inbox"+string(filepath.Separator)) {
			t.Fatalf("unsafe landing: %s %v", it.Path, info.Mode())
		}
	}
	noGuestPartials(t, d)
}

func TestGuestUploadNeverReplacesAFile(t *testing.T) {
	guestNetwork(t)
	d := startAlone(t, "Desk", "127.0.0.1:0")
	folder := canonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(folder, "image.jpg"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	post(t, d, "/v1/config", map[string]any{"receiving": map[string]any{"default_dir": folder, "conflict_policy": "replace"}}, 200)
	p := newTestPhone(t, openGuestPage(t, d).URL)
	offer := p.offer(guest.File{Name: "image.jpg", Size: 6})
	answerGuest(t, d, "approve")
	if r := p.send(offer.Upload, 0, []byte("theirs")); r.State != "done" {
		t.Fatalf("%+v", r)
	}
	mine, _ := os.ReadFile(filepath.Join(folder, "image.jpg"))
	theirs, _ := os.ReadFile(filepath.Join(folder, "image (1).jpg"))
	if string(mine) != "mine" || string(theirs) != "theirs" {
		t.Fatalf("%q %q", mine, theirs)
	}
	if left, _ := filepath.Glob(filepath.Join(folder, ".device-share-*")); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestGuestDeclineCancelAndDamage(t *testing.T) {
	guestNetwork(t)
	d := startAlone(t, "Desk", "127.0.0.1:0")
	p := newTestPhone(t, openGuestPage(t, d).URL)
	data := bytes.Repeat([]byte{7}, 1<<20+5)
	file := guest.File{Name: "a.bin", Size: int64(len(data))}

	offer := p.offer(file)
	answerGuest(t, d, "decline")
	if r := p.call(guest.Request{Op: "state", Upload: offer.Upload}, nil); r.State != "declined" {
		t.Fatalf("%+v", r)
	}
	if r := p.send(offer.Upload, 0, data); r.Error != "declined" {
		t.Fatalf("%+v", r)
	}

	// Cancelled midway: the question and the half file both go.
	offer = p.offer(file)
	answerGuest(t, d, "approve")
	p.call(guest.Request{Op: "put", Upload: offer.Upload}, data[:1<<20])
	p.call(guest.Request{Op: "cancel", Upload: offer.Upload}, nil)
	noGuestPartials(t, d)
	if r := p.call(guest.Request{Op: "put", Upload: offer.Upload, Offset: 1 << 20}, data[1<<20:]); r.Error != "gone" {
		t.Fatalf("%+v", r)
	}

	// A changed byte on the way, a repeated piece and a skipped one.
	offer = p.offer(file)
	answerGuest(t, d, "approve")
	body, err := p.client.Seal(guest.Request{Op: "put", Upload: offer.Upload}, data[:1<<20])
	if err != nil {
		t.Fatal(err)
	}
	damaged := bytes.Clone(body)
	damaged[len(damaged)/2] ^= 1
	if code, _ := p.post(damaged); code != 403 {
		t.Fatalf("altered piece: %d", code)
	}
	if code, _ := p.post(body); code != 200 {
		t.Fatalf("piece: %d", code)
	}
	if code, _ := p.post(body); code != 403 {
		t.Fatalf("replayed piece: %d", code)
	}
	// Asked again after a lost answer, it is taken as done. The size of the
	// finished file shows that it was not written twice.
	if r := p.call(guest.Request{Op: "put", Upload: offer.Upload}, data[:1<<20]); r.Error != "" || r.Offset != 1<<20 {
		t.Fatalf("%+v", r)
	}
	if r := p.call(guest.Request{Op: "put", Upload: offer.Upload, Offset: 1<<20 + 1}, data[1<<20+1:]); r.Error != "order" || r.Offset != 1<<20 {
		t.Fatalf("%+v", r)
	}
	if r := p.call(guest.Request{Op: "put", Upload: offer.Upload, Offset: 1 << 20}, data[1<<20:]); r.State != "done" {
		t.Fatalf("%+v", r)
	}

	// Changing who may send drops an accepted upload as well.
	offer = p.offer(file)
	answerGuest(t, d, "approve")
	p.call(guest.Request{Op: "put", Upload: offer.Upload}, data[:1<<20])
	post(t, d, "/v1/config", map[string]any{"receiving": map[string]bool{"require_approval": true}}, 200)
	if r := p.call(guest.Request{Op: "put", Upload: offer.Upload, Offset: 1 << 20}, data[1<<20:]); r.Error != "declined" {
		t.Fatalf("%+v", r)
	}
	if items := controlJSON[[]Item](t, d, "/v1/inbox"); len(items) != 1 {
		t.Fatalf("only the finished one belongs there: %+v", items)
	}
	noGuestPartials(t, d)
}

// A window waiting on home hears about the page at once.
func TestGuestWakesHome(t *testing.T) {
	guestNetwork(t)
	d := startAlone(t, "Desk", "127.0.0.1:0")
	woken := func(change func()) {
		t.Helper()
		revision := controlJSON[homeView](t, d, "/v1/home").Revision
		done := make(chan time.Duration, 1)
		start := time.Now()
		go func() {
			callControl(d, "GET", "/v1/home?background=1&since="+revision, nil)
			done <- time.Since(start)
		}()
		time.Sleep(200 * time.Millisecond)
		change()
		select {
		case took := <-done:
			if took > time.Second {
				t.Fatalf("home answered after %s", took)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("home was not woken")
		}
	}
	var v *guestView
	woken(func() { v = openGuestPage(t, d) })
	var p *testPhone
	woken(func() { p = newTestPhone(t, v.URL) })
	woken(func() { p.offer(guest.File{Name: "a", Size: 1}) })
	woken(func() { answerGuest(t, d, "decline") })
	woken(func() { callControl(d, "DELETE", "/v1/guest", nil) })
}

func TestGuestDoesNotBorrowAPairedName(t *testing.T) {
	guestNetwork(t)
	d := startAlone(t, "Desk", "127.0.0.1:0")
	other := startAlone(t, "iPhone", "127.0.0.1:0")
	post(t, d, "/v1/peers", other.status, 200)
	p := newTestPhone(t, openGuestPage(t, d).URL)
	p.offer(guest.File{Name: "a", Size: 1})
	if n := answerGuest(t, d, "decline"); n.Peer != "iPhone (browser)" {
		t.Fatal(n.Peer)
	}
}

func refused(t *testing.T, link string) {
	t.Helper()
	u, _ := url.Parse(link)
	waitFor(t, "the page to close", func() bool {
		res, err := (&http.Client{Timeout: time.Second}).Get("http://" + u.Host + "/")
		if err == nil {
			res.Body.Close()
		}
		return err != nil
	})
}

func TestGuestCloses(t *testing.T) {
	gone := guestNetwork(t)
	d := startAlone(t, "Desk", "127.0.0.1:0")
	isClosed := func() {
		t.Helper()
		waitFor(t, "no page", func() bool {
			code, raw := callControl(d, "GET", "/v1/guest", nil)
			return code == 200 && strings.TrimSpace(string(raw)) == "null"
		})
	}

	first := openGuestPage(t, d)
	second := openGuestPage(t, d) // one page at a time
	if first.URL == second.URL {
		t.Fatal("same code twice")
	}
	if code, _ := callControl(d, "DELETE", "/v1/guest", nil); code != 200 {
		t.Fatal(code)
	}
	refused(t, second.URL)
	isClosed()

	v := openGuestPage(t, d)
	p := newTestPhone(t, v.URL)
	offer := p.offer(guest.File{Name: "a", Size: 2 << 20})
	answerGuest(t, d, "approve")
	p.call(guest.Request{Op: "put", Upload: offer.Upload}, make([]byte, 1<<20))
	gone.Store(true)
	refused(t, v.URL)
	isClosed()
	noGuestPartials(t, d)
	if code, raw := callControl(d, "POST", "/v1/guest", []byte(`{"paths":[]}`)); code != 409 || !strings.Contains(string(raw), "Wi-Fi") {
		t.Fatalf("no network: %d %s", code, raw)
	}
	gone.Store(false)

	old := guestIdle
	guestIdle = 300 * time.Millisecond
	t.Cleanup(func() { guestIdle = old })
	v = openGuestPage(t, d)
	refused(t, v.URL)
	isClosed()
	guestIdle = old

	for _, bad := range []string{`{"paths":["relative"]}`, `{"paths":["/no/such/file"]}`, `{"paths":[],"extra":1}`, `nonsense`} {
		if code, _ := callControl(d, "POST", "/v1/guest", []byte(bad)); code != 400 {
			t.Fatalf("%s: %d", bad, code)
		}
	}

	// A request that cannot be served leaves the open page alone.
	v = openGuestPage(t, d)
	if code, _ := callControl(d, "POST", "/v1/guest", []byte(`{"paths":["/no/such/file"]}`)); code != 400 {
		t.Fatal(code)
	}
	newTestPhone(t, v.URL)

	// Stopping MeDrop closes the page.
	v = openGuestPage(t, d)
	post(t, d, "/v1/stop", map[string]any{}, 200)
	refused(t, v.URL)
}

func TestGuestAddress(t *testing.T) {
	lan := func(name, ip string) localNetwork { return localNetwork{Kind: "lan", Interface: name, Address: ip} }
	mesh := func(name, ip string) localNetwork { return localNetwork{Kind: "mesh", Interface: name, Address: ip} }
	for _, c := range []struct {
		networks []localNetwork
		route    string
		choice   string
		want     string
		kinds    []string
	}{
		{nil, "", "", "", nil},
		{[]localNetwork{mesh("utun3", "100.64.0.9")}, "100.64.0.9", "", "100.64.0.9", []string{"mesh"}},
		{[]localNetwork{mesh("utun3", "100.64.0.9")}, "100.64.0.9", "lan", "", []string{"mesh"}},
		{[]localNetwork{mesh("utun3", "100.64.0.9"), lan("en0", "192.168.1.4")}, "100.64.0.9", "", "192.168.1.4", []string{"lan", "mesh"}},
		{[]localNetwork{mesh("utun3", "100.64.0.9"), lan("en0", "192.168.1.4")}, "192.168.1.4", "mesh", "100.64.0.9", []string{"lan", "mesh"}},
		{[]localNetwork{mesh("utun3", "100.64.0.9"), lan("en0", "192.168.1.4")}, "100.64.0.9", "lan", "192.168.1.4", []string{"lan", "mesh"}},
		{[]localNetwork{lan("en0", "192.168.1.4")}, "192.168.1.4", "mesh", "", []string{"lan"}},
		{[]localNetwork{mesh("utun2", "100.64.0.5"), mesh("utun9", "100.64.0.9")}, "100.64.0.9", "mesh", "100.64.0.9", []string{"mesh"}},
		{[]localNetwork{lan("en0", "0.0.0.0"), lan("en1", "8.8.8.8"), mesh("utun0", "0.0.0.0"), mesh("utun1", "100.128.0.1")}, "", "", "", nil},
		{[]localNetwork{lan("zz9", "10.0.0.1"), lan("wlan0", "192.168.1.4")}, "", "", "192.168.1.4", []string{"lan"}},
		{[]localNetwork{lan("en0", "192.168.1.4"), lan("en7", "10.0.0.5")}, "10.0.0.5", "", "10.0.0.5", []string{"lan"}},
		{[]localNetwork{lan("p2p-wlan0-0", "192.168.49.1"), lan("wlan0", "192.168.1.4")}, "", "", "192.168.1.4", []string{"lan", "direct"}},
		{[]localNetwork{lan("p2p-wlan0-0", "192.168.49.1"), lan("wlan0", "192.168.1.4")}, "", "direct", "192.168.49.1", []string{"lan", "direct"}},
		{[]localNetwork{lan("p2p-wlan0-0", "192.168.49.1")}, "", "", "192.168.49.1", []string{"direct"}},
		{[]localNetwork{lan("en0", "10.0.0.5"), lan("bridge100", "192.168.2.1")}, "10.0.0.5", "", "192.168.2.1", []string{"lan"}},
		{[]localNetwork{lan("en0", "10.0.0.5"), lan("bridge100", "192.168.64.1")}, "", "", "10.0.0.5", []string{"lan"}},
		{[]localNetwork{lan("Ethernet", "10.0.0.5"), lan("Local Area Connection* 2", "192.168.137.1")}, "10.0.0.5", "", "192.168.137.1", []string{"lan"}},
	} {
		got, ok := guestAddress(c.networks, c.route, c.choice)
		if got.Address != c.want || ok != (c.want != "") {
			t.Fatalf("%+v %q %q: %+v", c.networks, c.route, c.choice, got)
		}
		if kinds := guestNetworkKinds(c.networks); !slices.Equal(kinds, c.kinds) {
			t.Fatalf("%+v kinds: got %v want %v", c.networks, kinds, c.kinds)
		}
	}
}

func TestGuestNetworkChoice(t *testing.T) {
	old := localNetworks
	hasMesh := true
	localNetworks = func() ([]localNetwork, error) {
		nets := []localNetwork{{Kind: "lan", Interface: "test0", Address: "127.0.0.1"}}
		if hasMesh {
			nets = append(nets, localNetwork{Kind: "mesh", Interface: "utun3", Address: "100.64.0.9"})
		}
		return nets, nil
	}
	t.Cleanup(func() { localNetworks = old })

	d := startAlone(t, "Desk", "127.0.0.1:0")
	file := filepath.Join(canonicalTempDir(t), "note.txt")
	if err := os.WriteFile(file, []byte("hi"), 0600); err != nil {
		t.Fatal(err)
	}
	v := openGuestPage(t, d, file)
	if v.Network != "lan" || !slices.Equal(v.Networks, []string{"lan", "mesh"}) {
		t.Fatalf("unexpected view: %+v", v)
	}
	var kept guestView
	if err := json.Unmarshal(post(t, d, "/v1/guest", map[string]any{"network": "lan", "keep_files": true}, 200), &kept); err != nil {
		t.Fatal(err)
	}
	if kept.URL == v.URL || kept.Network != "lan" || !slices.Equal(kept.Files, []string{"note.txt"}) {
		t.Fatalf("unexpected kept view: %+v", kept)
	}
	for _, bad := range []string{`{"paths":[],"network":"public"}`, `{"paths":["/a"],"keep_files":true}`} {
		if code, _ := callControl(d, "POST", "/v1/guest", []byte(bad)); code != 400 {
			t.Fatalf("%s: %d", bad, code)
		}
	}
	hasMesh = false
	*v = controlJSON[guestView](t, d, "/v1/guest")
	if !slices.Equal(v.Networks, []string{"lan"}) {
		t.Fatalf("expected lan only: %+v", v)
	}
	if code, raw := callControl(d, "POST", "/v1/guest", []byte(`{"paths":[],"network":"mesh"}`)); code != 409 || !strings.Contains(string(raw), "Tailscale") {
		t.Fatalf("missing mesh: %d %s", code, raw)
	}
}

func TestGuestAddKeepsTheLinkAndShares(t *testing.T) {
	old := localNetworks
	localNetworks = func() ([]localNetwork, error) {
		return []localNetwork{{Kind: "lan", Interface: "test0", Address: "127.0.0.1"}}, nil
	}
	t.Cleanup(func() { localNetworks = old })

	d := startAlone(t, "Desk", "127.0.0.1:0")
	dir := canonicalTempDir(t)
	paths := []string{filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")}
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("hi"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// With nothing open, adding opens a page.
	var first, second guestView
	if err := json.Unmarshal(post(t, d, "/v1/guest", map[string]any{"paths": paths[:1], "add": true, "shared": true}, 200), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(post(t, d, "/v1/guest", map[string]any{"paths": paths[1:], "add": true}, 200), &second); err != nil {
		t.Fatal(err)
	}
	if first.URL == "" || second.URL != first.URL || !slices.Equal(second.Files, []string{"a.txt", "b.txt"}) {
		t.Fatalf("add replaced the page: %+v then %+v", first, second)
	}
}
