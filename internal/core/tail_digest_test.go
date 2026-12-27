package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// wire hands a sender's requests straight to a receiver, so a test can stand
// in the middle.
type wire struct {
	mu     sync.Mutex
	to     *daemon
	cert   []byte
	hashed []string // digests promised before the content
	tails  int      // requests that promised one after it
	lanes  bool     // let the receiver offer several connections for a file
	meddle func(*http.Request) *http.Response
}

func (w *wire) RoundTrip(r *http.Request) (*http.Response, error) {
	w.mu.Lock()
	if r.Header.Get("X-Digest") == tailDigest {
		w.tails++
	} else {
		w.hashed = append(w.hashed, r.Header.Get("X-SHA256"))
	}
	w.mu.Unlock()
	if w.meddle != nil {
		if res := w.meddle(r); res != nil {
			return res, nil
		}
	}
	if r.Body == nil {
		r.Body = http.NoBody
	}
	var broken error
	r.Body = io.NopCloser(watched{r.Body, &broken})
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: w.cert}}}
	out := httptest.NewRecorder()
	w.to.receive(out, r)
	if broken != nil {
		return nil, broken
	}
	res := out.Result()
	if !w.lanes {
		res.Header.Del(laneHeader)
	}
	return res, nil
}

type watched struct {
	io.Reader
	err *error
}

func (r watched) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF {
		*r.err = err
	}
	return n, err
}

type tailFixture struct {
	*wire
	job     Job
	content []byte
	saved   string // folder outside the inbox, if any
}

func newTailFixture(t *testing.T, external bool) *tailFixture {
	t.Helper()
	dir := canonicalTempDir(t)
	for _, p := range []string{"inbox", ".partial"} {
		if err := os.Mkdir(filepath.Join(dir, p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	cert := []byte("tail fixture")
	f := &tailFixture{content: make([]byte, tailDigestFrom+12345)}
	d := &daemon{dir: dir, root: root, inbound: make(chan struct{}, 4), active: map[string]struct{}{}, data: db{
		Peers: map[string]Peer{"sender": {Name: "sender", Fingerprint: fingerprint(cert)}}}}
	if external {
		f.saved = canonicalTempDir(t)
		d.data.Config.Receiving = ReceivingSettings{DefaultDir: f.saved, ConflictPolicy: "rename"}
	}
	cleanupFixtureStore(t, d)
	f.wire = &wire{to: d, cert: cert}
	rand.Read(f.content)
	source := filepath.Join(canonicalTempDir(t), "film.mov")
	if err := os.WriteFile(source, f.content, 0600); err != nil {
		t.Fatal(err)
	}
	f.job = Job{ID: strings.Repeat("d", 64), Kind: "file", sums: &sumCache{},
		Files: []File{{Path: source, Name: "film.mov", Size: int64(len(f.content))}}}
	return f
}

func (f *tailFixture) send() (sendResult, error) {
	return sendFile(context.Background(), &http.Client{Transport: f.wire}, Peer{Address: "receiver:1"}, f.job, 0, f.job.Files[0], newTransferProgress(f.job))
}

func (f *tailFixture) wantReceived(t *testing.T, files int) {
	t.Helper()
	if got := len(f.to.data.Inbox); got != files {
		t.Fatalf("inbox has %d entries, want %d", got, files)
	}
	if files == 0 {
		if f.saved != "" {
			if left, _ := os.ReadDir(f.saved); len(left) != 0 {
				t.Fatalf("unverified file left behind: %v", left)
			}
		}
		if left, _ := os.ReadDir(filepath.Join(f.to.dir, "inbox")); len(left) != 0 {
			t.Fatalf("unverified file left behind: %v", left)
		}
		return
	}
	item := f.to.data.Inbox[0]
	path := item.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(f.to.dir, path)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, f.content) || item.Digest != fingerprint(f.content) {
		t.Fatalf("received something else: %v", err)
	}
}

func eachDestination(t *testing.T, run func(*testing.T, *tailFixture)) {
	for name, external := range map[string]bool{"inbox": false, "folder": true} {
		t.Run(name, func(t *testing.T) { run(t, newTailFixture(t, external)) })
	}
}

func TestLargeFileIsHashedWhileSending(t *testing.T) {
	eachDestination(t, func(t *testing.T, f *tailFixture) {
		if _, err := f.send(); err != nil {
			t.Fatal(err)
		}
		f.wantReceived(t, 1)
		if len(f.hashed) != 0 || f.tails != 2 {
			t.Fatalf("hashed before sending: %v, %d tails", f.hashed, f.tails)
		}
		// The sender never saw the receipt and tries again, even after a restart.
		f.job.sums = &sumCache{}
		if _, err := f.send(); err != nil {
			t.Fatal(err)
		}
		f.wantReceived(t, 1)
	})
}

func TestTailDigestResumesAPartialFile(t *testing.T) {
	eachDestination(t, func(t *testing.T, f *tailFixture) {
		f.meddle = func(r *http.Request) *http.Response {
			if r.Method == "PUT" {
				r.Body = io.NopCloser(io.LimitReader(r.Body, 5<<20))
			}
			return nil
		}
		if _, err := f.send(); err == nil {
			t.Fatal("a cut connection counted as sent")
		}
		f.wantReceived(t, 0)
		var resumed string
		f.meddle = func(r *http.Request) *http.Response {
			if r.Method == "PUT" {
				resumed = r.Header.Get("X-Offset")
			}
			return nil
		}
		if _, err := f.send(); err != nil {
			t.Fatal(err)
		}
		if resumed != strconv.Itoa(5<<20) {
			t.Fatalf("resumed at %q", resumed)
		}
		f.wantReceived(t, 1)
	})
}

// Everything but the digest arrived.
func TestTailDigestResumesAtTheEnd(t *testing.T) {
	f := newTailFixture(t, true)
	f.meddle = func(r *http.Request) *http.Response {
		if r.Method == "PUT" {
			r.Body = io.NopCloser(io.LimitReader(r.Body, int64(len(f.content))+7))
		}
		return nil
	}
	if _, err := f.send(); err == nil {
		t.Fatal("a missing digest counted as sent")
	}
	f.wantReceived(t, 0)
	f.meddle = nil
	if _, err := f.send(); err != nil {
		t.Fatal(err)
	}
	f.wantReceived(t, 1)
}

func TestTailDigestRejectsDeclaredBytesAfterDigest(t *testing.T) {
	for _, external := range []bool{false, true} {
		f := newTailFixture(t, external)
		f.meddle = func(r *http.Request) *http.Response {
			if r.Method == http.MethodPut {
				r.Body = io.NopCloser(io.MultiReader(r.Body, bytes.NewReader([]byte{0})))
				r.ContentLength++
			}
			return nil
		}
		if _, err := f.send(); err == nil {
			t.Fatal("accepted a body length with bytes after the digest")
		}
		f.wantReceived(t, 0)
	}
}

func TestResumeAfterSourceChanges(t *testing.T) {
	t.Run("tail digest refuses changed source metadata", func(t *testing.T) {
		f := newTailFixture(t, false)
		f.meddle = func(r *http.Request) *http.Response {
			if r.Method == http.MethodPut {
				r.Body = io.NopCloser(io.LimitReader(r.Body, 5<<20))
			}
			return nil
		}
		if _, err := f.send(); err == nil {
			t.Fatal("cut transfer counted as sent")
		}
		f.content[0] ^= 1
		if err := os.WriteFile(f.job.Files[0].Path, f.content, 0600); err != nil {
			t.Fatal(err)
		}
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(f.job.Files[0].Path, later, later); err != nil {
			t.Fatal(err)
		}
		f.meddle = nil
		if _, err := f.send(); err == nil {
			t.Fatal("resumed staging after the source metadata changed")
		}
		f.wantReceived(t, 0)
	})
	t.Run("pre-hashed source change is refused", func(t *testing.T) {
		f := newTailFixture(t, false)
		f.content = []byte("small original")
		f.job.Files[0].Size = int64(len(f.content))
		if err := os.WriteFile(f.job.Files[0].Path, f.content, 0600); err != nil {
			t.Fatal(err)
		}
		f.meddle = func(r *http.Request) *http.Response {
			if r.Method == http.MethodPut {
				r.Body = io.NopCloser(io.LimitReader(r.Body, 4))
			}
			return nil
		}
		if _, err := f.send(); err == nil {
			t.Fatal("cut transfer counted as sent")
		}
		f.content[0] ^= 1
		if err := os.WriteFile(f.job.Files[0].Path, f.content, 0600); err != nil {
			t.Fatal(err)
		}
		f.job.sums = &sumCache{}
		f.meddle = nil
		if _, err := f.send(); err == nil {
			t.Fatal("resumed staging after the source digest changed")
		}
		f.wantReceived(t, 0)
	})
}

func TestDamagedContentIsNeverPublished(t *testing.T) {
	for name, at := range map[string]int{"content": 9 << 20, "digest": tailDigestFrom + 12345 + 3} {
		t.Run(name, func(t *testing.T) {
			eachDestination(t, func(t *testing.T, f *tailFixture) {
				f.meddle = func(r *http.Request) *http.Response {
					if r.Method == "PUT" {
						all, _ := io.ReadAll(r.Body)
						all[at] ^= 1
						r.Body = io.NopCloser(bytes.NewReader(all))
					}
					return nil
				}
				if _, err := f.send(); err == nil || !strings.Contains(err.Error(), "422") {
					t.Fatalf("want a failed verification, got %v", err)
				}
				f.wantReceived(t, 0)
				f.meddle = nil // and nothing bad is kept for the retry
				if _, err := f.send(); err != nil {
					t.Fatal(err)
				}
				f.wantReceived(t, 1)
			})
		})
	}
}

func TestSourceChangedWhileSending(t *testing.T) {
	f := newTailFixture(t, false)
	f.meddle = func(r *http.Request) *http.Response {
		if r.Method == "PUT" {
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(f.job.Files[0].Path, later, later); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	if _, err := f.send(); err == nil {
		t.Fatal("sent a file that changed meanwhile")
	}
	f.wantReceived(t, 0)
}

func TestOlderReceiverGetsTheDigestFirst(t *testing.T) {
	f := newTailFixture(t, false)
	f.meddle = func(r *http.Request) *http.Response {
		if r.Header.Get("X-SHA256") == "" {
			return &http.Response{StatusCode: 400, Header: http.Header{}, Body: http.NoBody}
		}
		return nil
	}
	if _, err := f.send(); err != nil {
		t.Fatal(err)
	}
	f.wantReceived(t, 1)
	if f.tails != 1 {
		t.Fatalf("asked an older receiver %d times", f.tails)
	}
}

func TestReceiptForOtherContentIsRefused(t *testing.T) {
	f := newTailFixture(t, false)
	if _, err := f.send(); err != nil {
		t.Fatal(err)
	}
	f.content[0] ^= 1
	if err := os.WriteFile(f.job.Files[0].Path, f.content, 0600); err != nil {
		t.Fatal(err)
	}
	f.job.sums = &sumCache{}
	if _, err := f.send(); err == nil {
		t.Fatal("different content counted as delivered")
	}
}

func TestLargeFileWaitsForAnAnswer(t *testing.T) {
	a, b := startDaemonPair(t)
	post(t, b, "/v1/config", map[string]any{"receiving": map[string]bool{"require_approval": true}}, 200)
	source := filepath.Join(canonicalTempDir(t), "film.mov")
	content := bytes.Repeat([]byte("frame"), 4<<20)
	if err := os.WriteFile(source, content, 0600); err != nil {
		t.Fatal(err)
	}
	post(t, a, "/v1/send", map[string]any{"peer": "B", "kind": "file", "paths": []string{source}}, 202)
	waitFor(t, "a request", func() bool { return len(controlJSON[[]incomingNotice](t, b, "/v1/incoming")) == 1 })
	post(t, b, "/v1/incoming/decision", map[string]string{"id": controlJSON[[]incomingNotice](t, b, "/v1/incoming")[0].ID, "action": "approve"}, 200)
	waitFor(t, "completion", func() bool { return controlJSON[[]Job](t, a, "/v1/queue")[0].Status == "complete" })
	if got := controlJSON[[]Item](t, b, "/v1/inbox"); len(got) != 1 || got[0].Digest != fingerprint(content) {
		t.Fatalf("received %+v", got)
	}
}
