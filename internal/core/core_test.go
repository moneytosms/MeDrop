package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

func TestSafeNames(t *testing.T) {
	for _, s := range []string{"", "../x", "a/b", "a\\b", "C:", "CON.txt", "trailing.", "a\x00", ".."} {
		if safeName(s) {
			t.Errorf("accepted %q", s)
		}
	}
	if !safeName("report.pdf") {
		t.Fatal("valid name denied")
	}
}
func TestRealPeer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	type client struct{ addr, token string }
	aDir, bDir := t.TempDir(), t.TempDir()
	done := make(chan error, 2)
	go func() { done <- Run(ctx, aDir, "127.0.0.1:0", "A") }()
	go func() { done <- Run(ctx, bDir, "127.0.0.1:0", "B") }()
	defer func() {
		cancel()
		for i := 0; i < 2; i++ {
			if e := <-done; e != nil {
				t.Error(e)
			}
		}
	}()
	attach := func(dir string) client {
		limit := time.Now().Add(5 * time.Second)
		for time.Now().Before(limit) {
			a, ae := os.ReadFile(filepath.Join(dir, "control.addr"))
			tok, te := os.ReadFile(filepath.Join(dir, "control.token"))
			if ae == nil && te == nil {
				return client{string(a), string(tok)}
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("daemon did not publish control files")
		return client{}
	}
	a, b := attach(aDir), attach(bDir)
	do := func(c client, method, path, body string, status int, out any) {
		r, e := http.NewRequest(method, "http://"+c.addr+"/v1/"+path, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Authorization", "Bearer "+c.token)
		// This is a correctness check, not a latency target. Leave time for
		// sync hashing and loopback TLS while other race/build jobs run.
		s, e := (&http.Client{Timeout: 10 * time.Second}).Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer s.Body.Close()
		if s.StatusCode != status {
			bb, _ := io.ReadAll(s.Body)
			t.Fatalf("%s: %d %s", path, s.StatusCode, bb)
		}
		if out != nil {
			if e = json.NewDecoder(s.Body).Decode(out); e != nil {
				t.Fatal(e)
			}
		}
	}
	originReq, e := http.NewRequest("GET", "http://"+a.addr+"/v1/status", nil)
	if e != nil {
		t.Fatal(e)
	}
	originReq.Header.Set("Authorization", "Bearer "+a.token)
	originReq.Header.Set("Origin", "https://example.invalid")
	originRes, e := (&http.Client{Timeout: 2 * time.Second}).Do(originReq)
	if e != nil {
		t.Fatal(e)
	}
	originRes.Body.Close()
	if originRes.StatusCode != 403 {
		t.Fatalf("foreign Origin accepted: %d", originRes.StatusCode)
	}
	var ap, bp Peer
	do(a, "GET", "status", "", 200, &ap)
	do(b, "GET", "status", "", 200, &bp)
	attacker := &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		if fingerprint(raw[0]) != bp.Fingerprint {
			t.Error("wrong fixture server")
		}
		return nil
	}}}
	defer attacker.CloseIdleConnections()
	if r, e := (&http.Client{Transport: attacker, Timeout: 2 * time.Second}).Get("https://" + bp.Address); e == nil {
		r.Body.Close()
		t.Fatal("unauthenticated peer accepted")
	}
	data, _ := json.Marshal(bp)
	do(a, "POST", "peers", string(data), 200, nil)
	data, _ = json.Marshal(ap)
	do(b, "POST", "peers", string(data), 200, nil)
	src, dst := t.TempDir(), t.TempDir()
	for _, dd := range []*string{&src, &dst} {
		canon, e := filepath.EvalSymlinks(*dd)
		if e != nil {
			t.Fatal(e)
		}
		*dd = canon
	}
	if e := os.WriteFile(filepath.Join(src, "guide.txt"), []byte("first"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dst, "unrelated.txt"), []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	js := func(v any) string {
		d, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return string(d)
	}
	q := SyncRequest{Peer: "B", Grant: "docs", Source: src, DryRun: true}
	var sr SyncResult
	do(a, "POST", "sync", js(q), 409, &sr)
	do(b, "POST", "sync/grants", js(SyncGrant{Name: "docs", Peer: "A", Root: dst}), 200, nil)
	do(a, "POST", "sync", js(q), 200, &sr)
	if sr.Bytes != 5 || len(sr.Files) != 1 || sr.Files[0].Status != "create" {
		t.Fatalf("unexpected preview: %+v", sr)
	}
	if _, e := os.Stat(filepath.Join(dst, "guide.txt")); !os.IsNotExist(e) {
		t.Fatal("preview touched destination")
	}
	q.DryRun = false
	do(a, "POST", "sync", js(q), 200, &sr)
	if b, e := os.ReadFile(filepath.Join(dst, "guide.txt")); e != nil || string(b) != "first" {
		t.Fatalf("create: %q %v", b, e)
	}
	do(a, "POST", "sync", js(q), 200, &sr)
	if sr.Bytes != 0 || sr.Files[0].Status != "unchanged" {
		t.Fatalf("unexpected unchanged plan: %+v", sr)
	}
	if e := os.WriteFile(filepath.Join(src, "guide.txt"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	do(a, "POST", "sync", js(q), 200, &sr)
	if sr.Bytes != 7 || sr.Files[0].Status != "update" {
		t.Fatalf("unexpected update plan: %+v", sr)
	}
	if b, e := os.ReadFile(filepath.Join(dst, "guide.txt")); e != nil || string(b) != "changed" {
		t.Fatalf("replacement: %q %v", b, e)
	}
	if b, e := os.ReadFile(filepath.Join(dst, "unrelated.txt")); e != nil || string(b) != "keep" {
		t.Fatal("unrelated destination changed")
	}
	big := append(bytes.Repeat([]byte("A"), 65536), bytes.Repeat([]byte("B"), 65536)...)
	path := filepath.Join(src, "large.bin")
	if e := os.WriteFile(path, big, 0600); e != nil {
		t.Fatal(e)
	}
	do(a, "POST", "sync", js(q), 200, &sr)
	if sr.Bytes != int64(len(big)) {
		t.Fatalf("initial full transfer count: %+v", sr)
	}
	shifted := append([]byte("new!"), big...)
	if e := os.WriteFile(path, shifted, 0600); e != nil {
		t.Fatal(e)
	}
	do(a, "POST", "sync", js(q), 200, &sr)
	if sr.Bytes != 4 {
		t.Fatalf("shifted sync should transmit 4 literal bytes, got %+v", sr)
	}
	if out, e := os.ReadFile(filepath.Join(dst, "large.bin")); e != nil || !bytes.Equal(out, shifted) {
		t.Fatal("shifted delta did not converge")
	}
	do(b, "DELETE", "sync/grants/docs", "", 200, nil)
	do(a, "POST", "sync", js(q), 409, &sr)
	do(a, "POST", "send", `{"peer":"B","kind":"clipboard","text":"hello"}`, 202, nil)
	for limit := time.Now().Add(5 * time.Second); time.Now().Before(limit); {
		var items []Item
		do(b, "GET", "inbox", "", 200, &items)
		if len(items) > 0 {
			content, e := os.ReadFile(filepath.Join(bDir, items[0].Path))
			if e != nil || string(content) != "hello" || items[0].Kind != "clipboard" {
				t.Fatalf("received %q: %v", content, e)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("transfer not received")
}

func TestResumeAfterInterruption(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"inbox", ".partial"} {
		if e := os.Mkdir(filepath.Join(dir, p), 0700); e != nil {
			t.Fatal(e)
		}
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	raw := []byte("fixture cert")
	fp := fingerprint(raw)
	makeReceiver := func() *daemon {
		d := &daemon{dir: dir, root: root, inbound: make(chan struct{}, 4), active: map[string]struct{}{}, data: db{Peers: map[string]Peer{"peer": {Name: "peer", Fingerprint: fp}}}}
		cleanupFixtureStore(t, d)
		return d
	}
	d := makeReceiver()
	request := func(method, body, offset string, length int64) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://local/peer/v1/"+strings.Repeat("a", 64)+"-0", strings.NewReader(body))
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: raw}}}
		r.ContentLength = length
		r.Header.Set("X-File", "642e747874")
		r.Header.Set("X-Kind", "file")
		r.Header.Set("X-Total", "6")
		r.Header.Set("X-SHA256", fingerprint([]byte("abcdef")))
		if offset != "" {
			r.Header.Set("X-Offset", offset)
		}
		w := httptest.NewRecorder()
		d.receive(w, r)
		return w
	}
	if w := request("PUT", "abc", "0", 6); w.Code != 422 {
		t.Fatalf("short write: %d", w.Code)
	}
	d = makeReceiver()
	if w := request("HEAD", "", "", 0); w.Code != 200 || w.Header().Get("X-Offset") != "3" {
		t.Fatalf("resume probe: %d %v %s", w.Code, w.Header(), w.Body)
	}
	if w := request("PUT", "def", "3", 3); w.Code != 201 {
		t.Fatalf("resume: %d %s", w.Code, w.Body)
	}
	if len(d.data.Inbox) != 1 {
		t.Fatal("missing inbox entry")
	}
	got, e := root.ReadFile(d.data.Inbox[0].Path)
	if e != nil || string(got) != "abcdef" {
		t.Fatalf("resume output %q: %v", got, e)
	}
	if w := request("HEAD", "", "", 0); w.Header().Get("X-Complete") != "1" {
		t.Fatal("idempotency marker missing")
	}
}

func TestQueueSurvivesRealDaemonRestart(t *testing.T) {
	type instance struct {
		dir    string
		ctx    context.Context
		cancel context.CancelFunc
		done   chan error
		status Peer
	}
	start := func(dir, name, listen string) *instance {
		i := &instance{dir: dir, done: make(chan error, 1)}
		i.ctx, i.cancel = context.WithCancel(context.Background())
		go func() { i.done <- Run(i.ctx, dir, listen, name) }()
		t.Cleanup(func() {
			i.cancel()
			if e := <-i.done; e != nil {
				t.Error(e)
			}
		})
		return i
	}
	call := func(i *instance, method, path, body string, out any) error {
		addr, e := os.ReadFile(filepath.Join(i.dir, "control.addr"))
		if e != nil {
			return e
		}
		tok, e := os.ReadFile(filepath.Join(i.dir, "control.token"))
		if e != nil {
			return e
		}
		r, e := http.NewRequest(method, "http://"+string(addr)+"/v1/"+path, strings.NewReader(body))
		if e != nil {
			return e
		}
		r.Header.Set("Authorization", "Bearer "+string(tok))
		res, e := (&http.Client{Timeout: time.Second}).Do(r)
		if e != nil {
			return e
		}
		defer res.Body.Close()
		if res.StatusCode >= 300 {
			b, _ := io.ReadAll(res.Body)
			return fmt.Errorf("%d: %s", res.StatusCode, b)
		}
		if out != nil {
			return json.NewDecoder(res.Body).Decode(out)
		}
		return nil
	}
	wait := func(description string, f func() bool) {
		t.Helper()
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); {
			if f() {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", description)
	}
	stop := func(i *instance) {
		t.Helper()
		i.cancel()
		e := <-i.done
		i.done <- e
		if e != nil {
			t.Fatal(e)
		}
	}
	status := func(i *instance) {
		wait("status", func() bool {
			select {
			case err := <-i.done:
				i.done <- err
				t.Fatalf("daemon exited before status: %v", err)
			default:
			}
			return call(i, "GET", "status", "", &i.status) == nil
		})
	}
	dirA, dirB := t.TempDir(), t.TempDir()
	a, b := start(dirA, "A", "127.0.0.1:0"), start(dirB, "B", "127.0.0.1:0")
	status(a)
	status(b)
	pa, pb := a.status, b.status
	bogus, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	// Keep the deliberately failing preferred endpoint reserved throughout
	// the test: accepting and immediately closing guarantees a failed TLS
	// connection without hoping that the released port remains unused.
	var failedRoutes syncatomic.Int32
	bogusDone := make(chan struct{})
	go func() {
		defer close(bogusDone)
		for {
			conn, err := bogus.Accept()
			if err != nil {
				return
			}
			failedRoutes.Add(1)
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() { _ = bogus.Close(); <-bogusDone })
	alt := pb
	alt.Address = bogus.Addr().String()
	alt.Endpoints = []string{pb.Address}
	put := func(i *instance, peer Peer, requireExisting bool) {
		t.Helper()
		j, _ := json.Marshal(struct {
			Peer
			RequireExisting bool `json:"require_existing"`
		}{peer, requireExisting})
		if e := call(i, "POST", "peers", string(j), nil); e != nil {
			t.Fatal(e)
		}
	}
	checkPeer := func(i *instance, want Peer) {
		t.Helper()
		var peers []Peer
		if err := call(i, "GET", "peers", "", &peers); err != nil || len(peers) != 1 ||
			peers[0].Name != want.Name || peers[0].Fingerprint != want.Fingerprint ||
			peers[0].Address != want.Address || !slices.Equal(peers[0].Endpoints, want.Endpoints) {
			t.Fatalf("paired record changed or missing: got %+v, want %+v, error %v", peers, want, err)
		}
	}
	put(a, alt, false)
	put(b, pa, false)
	stop(b)
	var job Job
	if e := call(a, "POST", "send", `{"peer":"B","text":"persisted across daemon restarts","kind":"text"}`, &job); e != nil {
		t.Fatal(e)
	}
	wait("retry attempt while offline", func() bool {
		var q []Job
		return call(a, "GET", "queue", "", &q) == nil && len(q) == 1 && q[0].Attempts > 0
	})
	queueAction := func(action string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"action": action, "id": job.ID})
		if e := call(a, "POST", "queue", string(body), nil); e != nil {
			t.Fatalf("%s job: %v", action, e)
		}
	}
	queueAction("pause")
	var watch SyncWatch
	source := t.TempDir()
	source, e = filepath.EvalSymlinks(source)
	if e != nil {
		t.Fatal(e)
	}
	watchReq, _ := json.Marshal(map[string]any{"action": "add", "peer": "B", "grant": "docs", "source": source, "interval_seconds": 60})
	if e = call(a, "POST", "sync/watches", string(watchReq), &watch); e != nil || watch.ID == "" {
		t.Fatalf("add watch: %+v %v", watch, e)
	}
	action, _ := json.Marshal(map[string]string{"action": "pause", "id": watch.ID})
	if e = call(a, "POST", "sync/watches", string(action), nil); e != nil {
		t.Fatalf("pause watch: %v", e)
	}
	stop(a)
	// A real restart binds a new ephemeral listener, not a released port.
	a = start(dirA, "A", "127.0.0.1:0")
	status(a)
	if a.status.Fingerprint != pa.Fingerprint {
		t.Fatal("sender identity changed")
	}
	// The old endpoint list is durable before we explicitly update addresses.
	checkPeer(a, alt)
	var watches []SyncWatch
	if e = call(a, "GET", "sync/watches", "", &watches); e != nil || len(watches) != 1 || watches[0].ID != watch.ID || watches[0].Fingerprint != pb.Fingerprint || watches[0].Peer != "B" || watches[0].Grant != "docs" || !watches[0].Paused {
		t.Fatalf("watch not persisted: %+v %v", watches, e)
	}
	b = start(dirB, "B", "127.0.0.1:0")
	status(b)
	if b.status.Fingerprint != pb.Fingerprint {
		t.Fatal("receiver identity changed")
	}
	checkPeer(b, pa)
	// Only after checking both saved records and both identities, make a
	// pinned existing-peer edit to the new listeners. Retain the deliberately
	// failing preferred route so the resumed transfer still exercises fallback.
	reconnected := alt
	reconnected.Endpoints = []string{b.status.Address}
	put(a, reconnected, true)
	put(b, a.status, true)
	checkPeer(a, reconnected)
	checkPeer(b, a.status)
	var paused []Job
	if e := call(a, "GET", "queue", "", &paused); e != nil || len(paused) != 1 || paused[0].ID != job.ID || paused[0].TargetFingerprint != pb.Fingerprint || paused[0].Peer != "B" || paused[0].Attempts == 0 || paused[0].Status != "paused" {
		t.Fatalf("pause did not survive restart: %+v, %v", paused, e)
	}
	// Let the background worker tick while the receiving peer is available.
	time.Sleep(600 * time.Millisecond)
	var beforeResume []Item
	if e := call(b, "GET", "inbox", "", &beforeResume); e != nil || len(beforeResume) != 0 {
		t.Fatalf("paused job was sent: %+v, %v", beforeResume, e)
	}
	failedBeforeResume := failedRoutes.Load()
	queueAction("resume")
	wait("persisted queued transfer", func() bool {
		var entries []Item
		if call(b, "GET", "inbox", "", &entries) != nil || len(entries) != 1 {
			return false
		}
		payload, e := os.ReadFile(filepath.Join(dirB, entries[0].Path))
		return e == nil && string(payload) == "persisted across daemon restarts"
	})
	wait("successful route cache", func() bool {
		var peers []Peer
		return call(a, "GET", "peers", "", &peers) == nil && len(peers) == 1 &&
			peers[0].Fingerprint == pb.Fingerprint && peers[0].Address == b.status.Address &&
			slices.Equal(peers[0].Endpoints, []string{bogus.Addr().String()})
	})
	if failedRoutes.Load() <= failedBeforeResume {
		t.Fatal("resumed transfer did not try the failed preferred route")
	}
}

func TestRecoverAfterLinkBeforeMetadataCommit(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(fmt.Sprint(same), func(t *testing.T) {
			dir := t.TempDir()
			root, e := os.OpenRoot(dir)
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			raw := []byte("fixture cert")
			fp := fingerprint(raw)
			id := strings.Repeat("b", 64) + "-0"
			temp := filepath.Join(".partial", fp+"-"+id)
			final := filepath.Join("inbox", fp, id, "d.txt")
			for _, p := range []string{filepath.Dir(temp), filepath.Dir(final)} {
				if e = root.MkdirAll(p, 0700); e != nil {
					t.Fatal(e)
				}
			}
			dig := fingerprint([]byte("abcdef"))
			if e = root.WriteFile(temp, []byte("abcdef"), 0600); e != nil {
				t.Fatal(e)
			}
			if e = root.WriteFile(temp+".digest", []byte(dig+":6:642e747874::file"), 0600); e != nil {
				t.Fatal(e)
			}
			if same {
				e = root.Link(temp, final)
			} else {
				e = root.WriteFile(final, []byte("unrelated"), 0600)
			}
			if e != nil {
				t.Fatal(e)
			}
			d := &daemon{dir: dir, root: root, inbound: make(chan struct{}, 4), active: map[string]struct{}{}, data: db{Peers: map[string]Peer{"peer": {Name: "peer", Fingerprint: fp}}}}
			cleanupFixtureStore(t, d)
			r := httptest.NewRequest("PUT", "https://local/peer/v1/"+id, nil)
			r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: raw}}}
			r.Header.Set("X-File", "642e747874")
			r.Header.Set("X-Kind", "file")
			r.Header.Set("X-Total", "6")
			r.Header.Set("X-SHA256", dig)
			r.Header.Set("X-Offset", "6")
			w := httptest.NewRecorder()
			d.receive(w, r)
			if same {
				if w.Code != 201 || len(d.data.Inbox) != 1 {
					t.Fatalf("recovery failed: %d %s", w.Code, w.Body)
				}
			} else {
				b, e := root.ReadFile(final)
				if w.Code != 409 || len(d.data.Inbox) != 0 || e != nil || string(b) != "unrelated" {
					t.Fatalf("unrelated file not protected: %d %s %v", w.Code, b, e)
				}
			}
		})
	}
}

func TestActivePauseStopsCurrentWorkerBeforeResume(t *testing.T) {
	d := &daemon{
		dir:        t.TempDir(),
		data:       db{Queue: []Job{{ID: "active", Status: "sending"}}},
		jobCancels: map[string]context.CancelFunc{},
	}
	cleanupFixtureStore(t, d)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.jobCancels["active"] = cancel
	action := func(name string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1/queue", strings.NewReader(`{"id":"active","action":"`+name+`"}`))
		w := httptest.NewRecorder()
		d.control(w, r, Peer{})
		if w.Code != want {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	action("pause", 200)
	if ctx.Err() != context.Canceled || d.data.Queue[0].Status != "paused" {
		t.Fatal("pause did not save status and stop the in-flight worker")
	}
	r := contextReader{ctx: ctx, Reader: strings.NewReader("do not read after pause")}
	if n, err := r.Read(make([]byte, 10)); n != 0 || err != context.Canceled {
		t.Fatalf("paused hash read %d bytes, err=%v", n, err)
	}
	action("resume", 409)
	delete(d.jobCancels, "active")
	action("resume", 200)
	if d.data.Queue[0].Status != "queued" {
		t.Fatal("wanted same transfer requeued")
	}
}
