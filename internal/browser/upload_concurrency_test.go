package browser

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowserUploadPublishesAtMostOneOrdinarySubmission(t *testing.T) {
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	certificate := fixture.TLS.Certificates[0]
	fixture.Close()
	dir := t.TempDir()
	path, cert, key := filepath.Join(dir, "share.txt"), filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	pairKey, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	certBody := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})
	for p, data := range map[string][]byte{
		path: []byte("private file to download"), cert: certBody, key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pairKey}),
	} {
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	links, done := make(chan string, 2), make(chan error, 1)
	go func() {
		done <- ServeTLSWithUploads(ctx, path, "127.0.0.1:0", cert, key, dir, func(link string) { links <- link })
	}()
	var download, upload string
	select {
	case download = <-links:
	case e := <-done:
		t.Fatal(e)
	case <-ctx.Done():
		t.Fatal("no listener")
	}
	select {
	case upload = <-links:
	case e := <-done:
		t.Fatal(e)
	case <-ctx.Done():
		t.Fatal("no upload capability")
	}
	if upload == download || strings.HasPrefix(upload, download) {
		t.Fatal("upload and download tokens not independent")
	}
	base, err := url.Parse(upload)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certBody) {
		t.Fatal("could not load fixture root")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 4 * time.Second, Transport: transport}
	get, err := client.Get(upload)
	if err != nil {
		t.Fatal(err)
	}
	get.Body.Close()
	if get.StatusCode != http.StatusOK || get.Header.Get("Referrer-Policy") != "same-origin" ||
		!strings.Contains(get.Header.Get("Content-Security-Policy"), "form-action 'self'") {
		t.Fatal("browser upload form lost its same-origin policy")
	}
	submit := func(payload string) (int, error) {
		var raw bytes.Buffer
		w := multipart.NewWriter(&raw)
		part, e := w.CreateFormFile("file", "ordinary.txt")
		if e != nil {
			return 0, e
		}
		if _, e = part.Write([]byte(payload)); e != nil {
			return 0, e
		}
		if e = w.Close(); e != nil {
			return 0, e
		}
		r, e := http.NewRequestWithContext(ctx, http.MethodPost, upload, &raw)
		if e != nil {
			return 0, e
		}
		r.Header.Set("Content-Type", w.FormDataContentType())
		r.Header.Set("Origin", base.Scheme+"://"+base.Host)
		res, e := client.Do(r)
		if e != nil {
			return 0, e
		}
		res.Body.Close()
		return res.StatusCode, nil
	}
	start := make(chan struct{})
	type response struct {
		status int
		err    error
	}
	results := make(chan response, 2)
	for _, content := range []string{"ordinary body A", "ordinary body B"} {
		go func(body string) {
			<-start
			code, e := submit(body)
			results <- response{code, e}
		}(content)
	}
	close(start)
	success := 0
	for range 2 {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		switch r.status {
		case http.StatusCreated:
			success++
		case http.StatusGone, http.StatusTooManyRequests:
		default:
			t.Fatalf("unexpected upload status %d", r.status)
		}
	}
	if success != 1 {
		t.Fatal("not exactly one accepted submission")
	}
	code, e := submit("later body")
	if e != nil || code != http.StatusGone {
		t.Fatal(fmt.Errorf("capability not consumed: %d: %v", code, e))
	}
	paths, e := filepath.Glob(filepath.Join(dir, "upload-*"))
	if e != nil || len(paths) != 1 || !strings.HasSuffix(paths[0], "-ordinary.txt") {
		t.Fatalf("unexpected saved uploads: %v (%v)", paths, e)
	}
	content, e := os.ReadFile(paths[0])
	if e != nil || string(content) != "ordinary body A" && string(content) != "ordinary body B" {
		t.Fatal("published upload changed bytes")
	}
	cancel()
	select {
	case e = <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("listener did not stop")
	}
}
