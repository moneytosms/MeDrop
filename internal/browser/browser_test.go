package browser

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShare(t *testing.T) {
	p := filepath.Join(t.TempDir(), "test.txt")
	if e := os.WriteFile(p, []byte("example"), 0600); e != nil {
		t.Fatal(e)
	}
	c, cancel := context.WithCancel(context.Background())
	defer cancel()
	urls := make(chan string, 2)
	done := make(chan error, 1)
	go func() { done <- Serve(c, p, func(u string) { urls <- u }) }()
	var u string
	select {
	case u = <-urls:
	case e := <-done:
		t.Fatal(e)
	case <-time.After(3 * time.Second):
		t.Fatal("not ready")
	}
	res, e := http.Get(u)
	if e != nil {
		t.Fatal(e)
	}
	b, e := io.ReadAll(res.Body)
	res.Body.Close()
	if e != nil || res.StatusCode != 200 || string(b) != "example" || res.Header.Get("Content-Disposition") == "" {
		t.Fatal("bad response")
	}
	cancel()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not stop")
	}
}

func TestHTTPSShare(t *testing.T) {
	source := httptest.NewTLSServer(http.NotFoundHandler())
	certificate := source.TLS.Certificates[0]
	source.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "item")
	cert := filepath.Join(dir, "cert.pem")
	key := filepath.Join(dir, "key.pem")
	keyBody, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	certBody := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})
	for name, body := range map[string][]byte{path: []byte("private"), cert: certBody, key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyBody})} {
		if err = os.WriteFile(name, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err = ServeTLS(ctx, path, "0.0.0.0:0", cert, key, func(string) {}); err == nil {
		t.Fatal("accepted wildcard bind")
	}
	urls := make(chan string, 2)
	done := make(chan error, 1)
	go func() {
		done <- ServeTLSWithUploads(ctx, path, "127.0.0.1:0", cert, key, dir, func(u string) { urls <- u })
	}()
	var u string
	select {
	case u = <-urls:
	case err = <-done:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("timeout")
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certBody)
	h := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}}
	r, err := h.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	got, err := io.ReadAll(r.Body)
	if err != nil || string(got) != "private" || r.TLS.Version != tls.VersionTLS13 {
		t.Fatalf("HTTPS payload %q: %v", got, err)
	}
	upload := <-urls
	if strings.HasPrefix(upload, u) {
		t.Fatal("upload URL derived from download URL")
	}
	var encoded bytes.Buffer
	form := multipart.NewWriter(&encoded)
	file, err := form.CreateFormFile("file", "received.txt")
	if err != nil {
		t.Fatal(err)
	}
	file.Write([]byte("uploaded contents"))
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	resp, err := h.Post(upload, form.FormDataContentType(), &encoded)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload status: %s", resp.Status)
	}
	saved, err := filepath.Glob(filepath.Join(dir, "upload-*-received.txt"))
	if err != nil || len(saved) != 1 {
		t.Fatalf("saved: %v %v", saved, err)
	}
	stored, err := os.ReadFile(saved[0])
	if err != nil || string(stored) != "uploaded contents" {
		t.Fatalf("actual saved file %q: %v", stored, err)
	}

}
