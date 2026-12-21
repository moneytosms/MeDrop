package browser

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type contentLinks struct{ preview, upload string }

func runContentShare(t *testing.T, ctx context.Context, content ShareContent, opts ShareOptions) (contentLinks, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	published := make(chan contentLinks, 1)
	go func() {
		done <- ServeContent(ctx, content, opts, func(preview, upload string) error {
			published <- contentLinks{preview, upload}
			return nil
		})
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("share did not stop")
		}
	})
	select {
	case links := <-published:
		return links, done
	case <-time.After(5 * time.Second):
		t.Fatal("share did not publish a link")
	case err := <-done:
		t.Fatalf("share exited before publishing: %v", err)
	}
	return contentLinks{}, done
}

func contentResponse(t *testing.T, c *http.Client, endpoint, method string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return r, string(b)
}

func TestContentPreviewLiteralAndNoReferrer(t *testing.T) {
	text := "\n<p>A & B</p>\n“quoted” שלום"
	link := "https://example.test/path?q=%22quoted%22&n=2"
	links, _ := runContentShare(t, context.Background(), ShareContent{Text: text, URL: link}, ShareOptions{})
	if !strings.HasPrefix(links.preview, "http://127.0.0.1:") || links.upload != "" {
		t.Fatalf("unexpected capabilities: %+v", links)
	}
	c := &http.Client{Timeout: 3 * time.Second}
	r, body := contentResponse(t, c, links.preview, http.MethodGet)
	if r.StatusCode != http.StatusOK || r.Header.Get("Content-Disposition") != "" {
		t.Fatalf("not a preview: %s", r.Status)
	}
	for key, want := range map[string]string{
		"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer",
		"Cache-Control": "no-store", "Content-Type": "text/html; charset=utf-8",
	} {
		if got := r.Header.Get(key); got != want {
			t.Errorf("%s = %q; want %q", key, got, want)
		}
	}
	policy := r.Header.Get("Content-Security-Policy")
	if !strings.Contains(policy, "default-src 'none'") || !strings.Contains(policy, "script-src 'sha256-") || strings.Contains(policy, "unsafe-inline") {
		t.Fatalf("unexpected CSP: %s", policy)
	}
	for _, want := range []string{
		"&lt;p&gt;A &amp; B&lt;/p&gt;", "שלום", "q=%22quoted%22&amp;n=2",
		"noopener noreferrer", "target=\"_blank\"", "Expires at", "copy it manually", "Copy text", "Copy link",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
	if strings.Contains(body, "<p>A & B</p>") || strings.Contains(body, "Download file") || strings.Contains(body, "#ZgotmplZ") {
		t.Fatal("unexpected text, link, or file action")
	}
	r, body = contentResponse(t, c, links.preview, http.MethodHead)
	if r.StatusCode != http.StatusOK || body != "" {
		t.Fatalf("HEAD = %d, %q", r.StatusCode, body)
	}
	r, _ = contentResponse(t, c, links.preview, http.MethodPost)
	if r.StatusCode != http.StatusMethodNotAllowed || r.Header.Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST = %s", r.Status)
	}
	r, body = contentResponse(t, c, links.preview+"-invalid", http.MethodGet)
	if r.StatusCode != http.StatusNotFound || !strings.Contains(body, "Share unavailable") || strings.Contains(body, "quoted") || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("invalid capability: %s %q", r.Status, body)
	}
}

func TestContentRejectsInvalidInputBeforePublishing(t *testing.T) {
	cases := []struct {
		name    string
		content ShareContent
		opts    ShareOptions
	}{
		{"empty", ShareContent{}, ShareOptions{}},
		{"overlong text", ShareContent{Text: strings.Repeat("a", maxSharedText+1)}, ShareOptions{}},
		{"invalid utf8", ShareContent{Text: string([]byte{0xff})}, ShareOptions{}},
		{"overlong url", ShareContent{URL: "https://example.test/" + strings.Repeat("a", maxSharedURL)}, ShareOptions{}},
		{"non web url", ShareContent{URL: "file:///tmp/x"}, ShareOptions{}},
		{"network path", ShareContent{URL: "//example.test"}, ShareOptions{}},
		{"scheme only", ShareContent{URL: "https:example.test"}, ShareOptions{}},
		{"credential url", ShareContent{URL: "https://user:pass@example.test/"}, ShareOptions{}},
		{"bad url control", ShareContent{URL: "https://example.test/\u202e"}, ShareOptions{}},
		{"public bind", ShareContent{Text: "text"}, ShareOptions{Listen: "0.0.0.0:0", Cert: "x", Key: "y"}},
		{"explicit no TLS", ShareContent{Text: "text"}, ShareOptions{Listen: "127.0.0.1:0"}},
		{"upload no TLS", ShareContent{Text: "text"}, ShareOptions{UploadDir: t.TempDir()}},
		{"no file to limit", ShareContent{Text: "text"}, ShareOptions{DownloadLimit: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ServeContent(context.Background(), tc.content, tc.opts, func(_, _ string) error {
				t.Error("published an invalid share")
				return fmt.Errorf("stopped unexpected share")
			})
			if err == nil {
				t.Fatal("invalid content was accepted")
			}
		})
	}
}

func TestContentDeadlineStopsListener(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	links, done := runContentShare(t, ctx, ShareContent{Text: "short share"}, ShareOptions{})
	c := &http.Client{Timeout: 3 * time.Second}
	r, body := contentResponse(t, c, links.preview, http.MethodGet)
	if r.StatusCode != http.StatusOK || !strings.Contains(body, deadline.UTC().Format("2006-01-02T15:04:05Z")) {
		t.Fatal("preview does not disclose the actual deadline")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("share did not stop when its context expired")
	}
	if r, err := c.Get(links.preview); err == nil {
		r.Body.Close()
		t.Fatal("expired listener still answers")
	}
}

func TestContentFileLimitIsAtomicAndDoesNotRemoveText(t *testing.T) {
	seed := httptest.NewTLSServer(http.NotFoundHandler())
	certificate := seed.TLS.Certificates[0]
	seed.Close()
	dir := t.TempDir()
	cert, key, file := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), filepath.Join(dir, "file.txt")
	keyDER, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})
	for p, b := range map[string][]byte{
		cert: certPEM, key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), file: []byte("shared file"),
	} {
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("invalid test root")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	defer transport.CloseIdleConnections()
	c := &http.Client{Transport: transport, Timeout: 4 * time.Second}
	links, _ := runContentShare(t, context.Background(), ShareContent{Text: "keep this text", File: file},
		ShareOptions{Listen: "127.0.0.1:0", Cert: cert, Key: key, DownloadLimit: 2})
	r, body := contentResponse(t, c, links.preview, http.MethodGet)
	if r.StatusCode != http.StatusOK || !strings.Contains(body, "Download attempts left: 2") || !strings.Contains(body, "keep this text") {
		t.Fatalf("unexpected preview: %s", r.Status)
	}
	endpoint := links.preview + "?download=1"
	r, body = contentResponse(t, c, endpoint, http.MethodHead)
	if r.StatusCode != http.StatusOK || body != "" || r.ContentLength != int64(len("shared file")) {
		t.Fatalf("download HEAD: %s %q", r.Status, body)
	}
	req, _ := http.NewRequest(http.MethodGet, endpoint, nil)
	req.Header.Set("Range", "bytes=0-1")
	r, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("limited file allowed Range: %s", r.Status)
	}
	const attempts = 6
	results := make(chan int, attempts)
	var wg sync.WaitGroup
	for range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := c.Get(endpoint)
			if err != nil {
				t.Error(err)
				return
			}
			defer r.Body.Close()
			b, err := io.ReadAll(r.Body)
			if err != nil || r.StatusCode == http.StatusOK && !bytes.Equal(b, []byte("shared file")) {
				t.Errorf("file %q: %v", b, err)
			}
			results <- r.StatusCode
		}()
	}
	wg.Wait()
	close(results)
	got := map[int]int{}
	for status := range results {
		got[status]++
	}
	if want := map[int]int{http.StatusOK: 2, http.StatusGone: 4}; !reflect.DeepEqual(got, want) {
		t.Fatalf("download results %v; want %v", got, want)
	}
	r, body = contentResponse(t, c, links.preview, http.MethodGet)
	if r.StatusCode != http.StatusOK || !strings.Contains(body, "keep this text") || !strings.Contains(body, "No file download attempts remain") {
		t.Fatalf("file attempt count removed unrelated text: %s", r.Status)
	}
}
