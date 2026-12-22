package tui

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
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/skip2/go-qrcode"
)

func TestBrowserUploadReviewExplicitHTTPSAndIndependentCapability(t *testing.T) {
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	cert := fixture.TLS.Certificates[0]
	fixture.Close()
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})
	keyDER, e := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if e != nil {
		t.Fatal(e)
	}
	certPath, keyPath := filepath.Join(t.TempDir(), "cert.pem"), filepath.Join(t.TempDir(), "key.pem")
	if e = os.WriteFile(certPath, certPEM, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0600); e != nil {
		t.Fatal(e)
	}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "ordinary.txt"), []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var m tea.Model = screen{ctx: ctx, title: "Overview", width: 160, height: 40}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	press := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	step(press("X", false))
	step(press("t", false))
	step(press("preview text", true))
	step(enter)
	step(press("u", false))
	if m.(screen).browserShare.phase != "review" || !strings.Contains(m.View(), "Receive uploads: disabled") {
		t.Fatal("loopback default enabled upload")
	}
	step(press("h", false))
	step(press("127.0.0.1:0", true))
	step(enter)
	step(press(certPath, true))
	step(enter)
	step(press(keyPath, true))
	prepare := step(enter)
	if prepare == nil {
		t.Fatal("no HTTPS prepare")
	}
	step(prepare())
	if !strings.Contains(m.View(), "Receive uploads: disabled") {
		t.Fatal("HTTPS enabled upload implicitly")
	}
	if step(press("u", true)) != nil || m.(screen).browserShare.phase != "review" {
		t.Fatal("pasted upload option")
	}
	step(press("u", false))
	step(press(dir, true))
	prep := step(enter)
	if prep == nil {
		t.Fatal("no directory preparation")
	}
	prepared := prep().(browserUploadPrepared)
	if prepared.directory == nil {
		t.Fatal("directory preparation failed")
	}
	t.Cleanup(func() {
		cancel()
		if e := prepared.directory.Close(); e != nil {
			t.Errorf("close unused upload directory: %v", e)
		}
	})
	step(prepared)
	v := strings.ReplaceAll(m.View(), "\n", "")
	if !strings.Contains(v, "Exact held destination: "+strconv.QuoteToASCII(dir)) || !strings.Contains(v, "one successful file up to 64 MiB") || !strings.Contains(v, "No overwrite") || !strings.Contains(v, "expires with share") || strings.Contains(v, "/upload/") {
		t.Fatal("incomplete review or premature upload token", v)
	}
	if entries, e := os.ReadDir(dir); e != nil || len(entries) != 1 {
		t.Fatal("directory written before approval")
	}
	if step(press("y", true)) != nil {
		t.Fatal("pasted upload approval")
	}
	step(tea.WindowSizeMsg{Width: 45, Height: 12})
	if step(press("y", false)) != nil {
		t.Fatal("blind approval")
	}
	for i := 0; i < 80; i++ {
		step(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	step(tea.WindowSizeMsg{Width: 30, Height: 7})
	if step(press("y", false)) != nil {
		t.Fatal("tiny upload approval")
	}
	step(tea.WindowSizeMsg{Width: 160, Height: 40})
	start := step(press("y", false))
	if start == nil || step(press("y", false)) != nil {
		t.Fatal("not exact one share")
	}
	started := start().(browserShareStarted)
	monitored := false
	t.Cleanup(func() {
		cancel()
		if started.done != nil && !monitored {
			select {
			case <-started.done:
			case <-time.After(5 * time.Second):
				t.Error("upload listener cleanup did not finish")
			}
		}
	})
	monitor := step(started)
	d := m.(screen).browserShare
	if monitor == nil || !validBrowserShareLinks(d.link, d.uploadLink, d.secureAddr, true) || !strings.Contains(m.View(), d.link) || !strings.Contains(m.View(), d.uploadLink) {
		t.Fatal("invalid or undisplayed independent capabilities", m.View())
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certPEM)
	c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}}
	res, e := c.Get(d.uploadLink)
	if e != nil {
		t.Fatal(e)
	}
	body, e := io.ReadAll(res.Body)
	res.Body.Close()
	if e != nil || res.StatusCode != 200 || !strings.Contains(string(body), "64 MiB") || res.Header.Get("Referrer-Policy") != "same-origin" {
		t.Fatal("wrong upload form")
	}
	u, e := url.Parse(d.uploadLink)
	if e != nil {
		t.Fatal(e)
	}
	post := func(origin string) int {
		t.Helper()
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		part, e := w.CreateFormFile("file", "ordinary.txt")
		if e != nil {
			t.Fatal(e)
		}
		part.Write([]byte("exact incoming"))
		w.Close()
		req, e := http.NewRequest(http.MethodPost, d.uploadLink, &buf)
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("Origin", origin)
		res, e := c.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if post("https://wrong.invalid") != 403 || post(u.Scheme+"://"+u.Host) != 201 || post(u.Scheme+"://"+u.Host) != 410 {
		t.Fatal("origin/replay protection lost")
	}
	got, e := os.ReadFile(filepath.Join(dir, "ordinary.txt"))
	if e != nil || string(got) != "original" {
		t.Fatal("existing file replaced")
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 2 {
		t.Fatal("one upload not published")
	}
	for _, f := range entries {
		if f.Name() == "ordinary.txt" {
			continue
		}
		got, e := os.ReadFile(filepath.Join(dir, f.Name()))
		if e != nil || string(got) != "exact incoming" {
			t.Fatal("wrong uploaded bytes")
		}
	}
	// QR retains the preview capability only; never encodes the upload secret.
	qrPath := filepath.Join(t.TempDir(), "preview.png")
	step(press("q", false))
	step(press(qrPath, true))
	step(enter)
	if !strings.Contains(m.View(), "preview link only, never the upload") || strings.Contains(m.View(), d.uploadLink) {
		t.Fatal("QR review leaked upload link")
	}
	save := step(press("y", false))
	if save == nil {
		t.Fatal("QR save unavailable")
	}
	step(save())
	want, e := qrcode.Encode(d.link, qrcode.Medium, 384)
	if e != nil {
		t.Fatal(e)
	}
	got, e = os.ReadFile(qrPath)
	if e != nil || !bytes.Equal(got, want) {
		t.Fatal("QR encoded wrong capability")
	}
	step(press("s", false))
	step(monitor())
	monitored = true
	if strings.Contains(m.View(), d.link) || strings.Contains(m.View(), d.uploadLink) {
		t.Fatal("stopped credential visible")
	}
	if r, e := c.Get(d.uploadLink); e == nil {
		r.Body.Close()
		t.Fatal("stopped upload remained active")
	}
}
