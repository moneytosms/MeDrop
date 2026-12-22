package tui

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"github.com/skip2/go-qrcode"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestBrowserPrivateHTTPSReviewHiddenPathsAndImmutableIdentity(t *testing.T) {
	now := time.Now()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(3 * time.Minute), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, e := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	kder, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		t.Fatal(e)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	certPath, keyPath := filepath.Join(t.TempDir(), "private-selected-cert.pem"), filepath.Join(t.TempDir(), "private-selected-key.pem")
	if e = os.WriteFile(certPath, certPEM, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder}), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var m tea.Model = screen{ctx: ctx, title: "Overview", width: 100, height: 30}
	step := func(msg tea.Msg) tea.Cmd { var cmd tea.Cmd; m, cmd = m.Update(msg); return cmd }
	press := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	clear := tea.KeyMsg{Type: tea.KeyCtrlU}
	step(press("X", false))
	step(press("t", false))
	step(press("<private literal>", true))
	step(enter)
	if !strings.Contains(m.View(), "loopback-only") || !strings.Contains(m.View(), "h Configure explicit private HTTPS") {
		t.Fatal("default not clearly loopback", m.View())
	}
	if step(press("h", true)) != nil || m.(screen).browserShare.phase != "review" {
		t.Fatal("pasted TLS action")
	}
	step(press("h", false))
	step(press("8.8.8.8:443", true))
	step(enter)
	if m.(screen).browserShare.phase != "tls-address" || !strings.Contains(m.View(), "assigned private") {
		t.Fatal("public address accepted")
	}
	step(clear)
	step(press("0.0.0.0:0", true))
	step(enter)
	if m.(screen).browserShare.phase != "tls-address" {
		t.Fatal("wildcard accepted")
	}
	step(clear)
	step(press("127.0.0.1:0", true))
	step(enter)
	step(press(certPath, true))
	if strings.Contains(m.View(), certPath) || !strings.Contains(m.View(), "Selection entered") {
		t.Fatal("cert path displayed")
	}
	step(enter)
	step(press(keyPath, true))
	if strings.Contains(m.View(), keyPath) || strings.Contains(m.View(), certPath) {
		t.Fatal("key/cert path displayed")
	}
	prepare := step(enter)
	if prepare == nil || m.(screen).browserShare.phase != "tls-preparing" {
		t.Fatal("no explicit preparation")
	}
	step(prepare())
	digest := sha256.Sum256(der)
	v := m.View()
	if !strings.Contains(v, "HTTPS bind: 127.0.0.1:0") || !strings.Contains(v, "IP SAN: 127.0.0.1") || !strings.Contains(v, hex.EncodeToString(digest[:])) || !strings.Contains(v, "<private literal>") || strings.Contains(v, certPath) || strings.Contains(v, keyPath) || strings.Contains(v, "https://127.0.0.1:") {
		t.Fatal("missing safe reviewed identity or premature capability", v)
	}
	if e = os.WriteFile(certPath, []byte("replaced"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(keyPath); e != nil {
		t.Fatal(e)
	}
	if step(press("y", true)) != nil {
		t.Fatal("pasted HTTPS consent")
	}
	step(tea.WindowSizeMsg{Width: 45, Height: 12})
	if step(press("y", false)) != nil {
		t.Fatal("blind HTTPS consent")
	}
	for i := 0; i < 50; i++ {
		step(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	step(tea.WindowSizeMsg{Width: 30, Height: 8})
	if step(press("y", false)) != nil {
		t.Fatal("tiny HTTPS consent")
	}
	step(tea.WindowSizeMsg{Width: 100, Height: 30})
	start := step(press("y", false))
	if start == nil || step(press("y", false)) != nil {
		t.Fatal("not exact one HTTPS start")
	}
	monitor := step(start())
	d := m.(screen).browserShare
	if monitor == nil || !validReviewedBrowserCapability(d.link, "127.0.0.1:0") || !strings.HasPrefix(d.link, "https://127.0.0.1:") || d.expiry.After(tpl.NotAfter) {
		t.Fatal("wrong reviewed capability or expiry", m.View())
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certPEM)
	client := http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}, Timeout: 3 * time.Second}
	response, e := client.Get(d.link)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := io.ReadAll(response.Body)
	response.Body.Close()
	if e != nil || response.StatusCode != 200 || response.TLS.Version != tls.VersionTLS13 || !strings.Contains(string(raw), "&lt;private literal&gt;") {
		t.Fatal("prepared identity did not serve exact content")
	}
	qrPath := filepath.Join(t.TempDir(), "https-share.png")
	step(press("q", false))
	step(press(qrPath, true))
	step(enter)
	if !strings.Contains(strings.ReplaceAll(m.View(), "\n", ""), "Loopback-only QR") {
		t.Fatal("TLS loopback QR missing same-device warning")
	}
	qr := step(press("y", false))
	if qr == nil {
		t.Fatal("missing reviewed TLS QR export")
	}
	step(qr())
	want, e := qrcode.Encode(d.link, qrcode.Medium, 384)
	if e != nil {
		t.Fatal(e)
	}
	got, e := os.ReadFile(qrPath)
	if e != nil || !bytes.Equal(got, want) {
		t.Fatal("HTTPS QR not exact capability")
	}
	step(press("s", false))
	step(monitor())
	if strings.Contains(m.View(), d.link) || !strings.Contains(m.View(), "Capability no longer active") {
		t.Fatal("TLS capability not stopped")
	}
	for _, bad := range []string{"https://8.8.8.8:443/" + strings.Repeat("a", 48), "http://127.0.0.1:443/" + strings.Repeat("a", 48), "https://127.0.0.1:444/" + strings.Repeat("a", 48)} {
		if validReviewedBrowserCapability(bad, "127.0.0.1:443") {
			t.Fatal("mismatched capability accepted")
		}
	}
}
