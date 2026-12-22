package browser

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func uploadFixtureBody(t *testing.T, text string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, e := w.CreateFormFile("file", "ordinary.txt")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = io.WriteString(part, text); e != nil {
		t.Fatal(e)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes(), w.FormDataContentType()
}
func canonicalFixtureDir(t *testing.T) string {
	t.Helper()
	p, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	p, e = filepath.Abs(p)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func TestReviewedUploadDirectoryExactRootAndOneUseTLS(t *testing.T) {
	now := time.Now()
	cert, key, pem, _ := makeIdentityFixture(t, net.ParseIP("127.0.0.1"), now.Add(-time.Minute), now.Add(3*time.Minute))
	identity, e := PrepareTLSIdentity(t.Context(), "127.0.0.1:0", cert, key)
	if e != nil {
		t.Fatal(e)
	}
	parent := canonicalFixtureDir(t)
	dir := filepath.Join(parent, "chosen")
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(parent, "alias")
	if e = os.Symlink(dir, link); e == nil {
		if _, e = PrepareUploadDirectory(t.Context(), link); e == nil {
			t.Fatal("symlink directory accepted")
		}
	}
	if _, e = PrepareUploadDirectory(t.Context(), filepath.VolumeName(dir)+string(filepath.Separator)); e == nil {
		t.Fatal("filesystem root accepted")
	}
	oldPath := filepath.Join(dir, "ordinary.txt")
	if e = os.WriteFile(oldPath, []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	// Replace the reviewed path before serving. On platforms which deny
	// renaming a held directory, that denial is itself safe.
	stale, e := PrepareUploadDirectory(t.Context(), dir)
	if e != nil {
		t.Fatal(e)
	}
	moved := filepath.Join(parent, "moved")
	if e = os.Rename(dir, moved); e == nil {
		if e = os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
		if e = ServeContentWithIdentityAndUpload(t.Context(), ShareContent{Text: "must not serve"}, identity, stale, func(string, string) error { t.Fatal("changed path published"); return nil }); e == nil {
			t.Fatal("replaced root accepted")
		}
		if e = os.Remove(dir); e != nil {
			t.Fatal(e)
		}
		if e = os.Rename(moved, dir); e != nil {
			t.Fatal(e)
		}
	} else {
		stale.Close()
	}
	directory, e := PrepareUploadDirectory(t.Context(), dir)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	links := make(chan [2]string, 1)
	done := make(chan error, 1)
	go func() {
		done <- ServeContentWithIdentityAndUpload(ctx, ShareContent{Text: "preview"}, identity, directory, func(preview, upload string) error { links <- [2]string{preview, upload}; return nil })
	}()
	var cap [2]string
	select {
	case cap = <-links:
	case e = <-done:
		t.Fatal(e)
	case <-time.After(3 * time.Second):
		t.Fatal("no upload listener")
	}
	if cap[0] == cap[1] || !strings.Contains(cap[1], "/upload/") {
		t.Fatal("capabilities not independent")
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pem)
	c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}}
	res, e := c.Get(cap[1])
	if e != nil {
		t.Fatal(e)
	}
	body, e := io.ReadAll(res.Body)
	res.Body.Close()
	if e != nil || res.StatusCode != 200 || res.Header.Get("Referrer-Policy") != "same-origin" || !strings.Contains(string(body), "64 MiB") {
		t.Fatal("upload form changed")
	}
	res, e = c.Get(cap[0])
	if e != nil {
		t.Fatal(e)
	}
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("preview referrer guard")
	}
	u, e := url.Parse(cap[1])
	if e != nil {
		t.Fatal(e)
	}
	origin := u.Scheme + "://" + u.Host
	post := func(origin string) int {
		t.Helper()
		body, ct := uploadFixtureBody(t, "incoming exact bytes")
		r, e := http.NewRequest(http.MethodPost, cap[1], bytes.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Content-Type", ct)
		r.Header.Set("Origin", origin)
		res, e := c.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if post("https://example.invalid") != 403 {
		t.Fatal("invalid origin accepted")
	}
	if entries, e := os.ReadDir(dir); e != nil || len(entries) != 1 {
		t.Fatal("invalid origin wrote bytes")
	}
	// Once the listener owns the held root, a rename must not redirect writes.
	publishDir := dir
	if e = os.Rename(dir, moved); e == nil {
		if e = os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
		publishDir = moved
	}
	if post(origin) != 201 || post(origin) != 410 {
		t.Fatal("one-use upload contract")
	}
	entries, e := os.ReadDir(publishDir)
	if e != nil || len(entries) != 2 {
		t.Fatal("wrong published directory")
	}
	got, e := os.ReadFile(filepath.Join(publishDir, "ordinary.txt"))
	if e != nil || string(got) != "keep" {
		t.Fatal("existing file overwritten")
	}
	for _, entry := range entries {
		if entry.Name() == "ordinary.txt" {
			continue
		}
		got, e := os.ReadFile(filepath.Join(publishDir, entry.Name()))
		if e != nil || string(got) != "incoming exact bytes" || !strings.HasPrefix(entry.Name(), "upload-") {
			t.Fatal("wrong published file")
		}
	}
	if publishDir != dir {
		if entries, e = os.ReadDir(dir); e != nil || len(entries) != 0 {
			t.Fatal("replacement directory received upload")
		}
	}
	cancel()
	select {
	case e = <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not stop")
	}
	if res, e = c.Get(cap[1]); e == nil {
		res.Body.Close()
		t.Fatal("upload still active after stop")
	}
	if e = ServeContentWithIdentityAndUpload(t.Context(), ShareContent{Text: "retry"}, identity, directory, func(string, string) error { t.Fatal("reviewed root reused"); return nil }); e == nil {
		t.Fatal("root could be reused")
	}
}

type cancelUploadReader struct {
	reader io.Reader
	cancel context.CancelFunc
}

func (r *cancelUploadReader) Read(p []byte) (int, error) { r.cancel(); return r.reader.Read(p) }
func TestUploadExpiryAndCanceledRequestNeverPublish(t *testing.T) {
	dir := canonicalFixtureDir(t)
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	expiredMux := http.NewServeMux()
	stop := registerUpload(expiredMux, root, "/upload/test", "localhost", time.Now().Add(-time.Second))
	defer stop()
	get := httptest.NewRecorder()
	expiredMux.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "https://localhost/upload/test", nil))
	if get.Code != 410 || strings.Contains(get.Body.String(), "<form") {
		t.Fatal("expired form remained active")
	}
	raw, ct := uploadFixtureBody(t, "never publish")
	r := httptest.NewRequest(http.MethodPost, "https://localhost/upload/test", bytes.NewReader(raw))
	r.Header.Set("Origin", "https://localhost")
	r.Header.Set("Content-Type", ct)
	res := httptest.NewRecorder()
	expiredMux.ServeHTTP(res, r)
	if res.Code != 410 {
		t.Fatal("expired upload accepted")
	}
	mux := http.NewServeMux()
	stop2 := registerUpload(mux, root, "/upload/test", "localhost", time.Now().Add(time.Minute))
	defer stop2()
	ctx, cancel := context.WithCancel(t.Context())
	r = httptest.NewRequest(http.MethodPost, "https://localhost/upload/test", bytes.NewReader(raw)).WithContext(ctx)
	r.Header.Set("Origin", "https://localhost")
	r.Header.Set("Content-Type", ct)
	cancel()
	res = httptest.NewRecorder()
	mux.ServeHTTP(res, r)
	if res.Code != 410 {
		t.Fatal("cancelled upload accepted")
	}
	// A context canceled while the body is being read must not publish
	// even if the buffered multipart bytes are otherwise complete.
	midCtx, midCancel := context.WithCancel(t.Context())
	r = httptest.NewRequest(http.MethodPost, "https://localhost/upload/test", &cancelUploadReader{reader: bytes.NewReader(raw), cancel: midCancel}).WithContext(midCtx)
	r.Header.Set("Origin", "https://localhost")
	r.Header.Set("Content-Type", ct)
	res = httptest.NewRecorder()
	mux.ServeHTTP(res, r)
	if res.Code != 410 {
		t.Fatal("midstream canceled upload was not refused", res.Code)
	}
	if entries, e := os.ReadDir(dir); e != nil || len(entries) != 0 {
		t.Fatal("expired/canceled upload staged or published bytes")
	}
}

func TestPreparedUploadListenerExpiry(t *testing.T) {
	now := time.Now()
	cert, key, _, _ := makeIdentityFixture(t, net.ParseIP("127.0.0.1"), now.Add(-time.Minute), now.Add(time.Minute))
	i, e := PrepareTLSIdentity(t.Context(), "127.0.0.1:0", cert, key)
	if e != nil {
		t.Fatal(e)
	}
	dir := canonicalFixtureDir(t)
	root, e := PrepareUploadDirectory(t.Context(), dir)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 750*time.Millisecond)
	defer cancel()
	links := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- ServeContentWithIdentityAndUpload(ctx, ShareContent{Text: "expires"}, i, root, func(_, upload string) error { links <- upload; return nil })
	}()
	var upload string
	select {
	case upload = <-links:
	case e = <-done:
		t.Fatal(e)
	case <-time.After(3 * time.Second):
		t.Fatal("listener not ready")
	}
	select {
	case e = <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("upload listener did not expire")
	}
	u, e := url.Parse(upload)
	if e != nil {
		t.Fatal(e)
	}
	c, e := net.DialTimeout("tcp", u.Host, 300*time.Millisecond)
	if e == nil {
		c.Close()
		t.Fatal("upload socket stayed open after expiry")
	}
	if entries, e := os.ReadDir(dir); e != nil || len(entries) != 0 {
		t.Fatal("expired share wrote files")
	}
}
