package browser

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeIdentityFixture(t *testing.T, ip net.IP, begin, end time.Time) (string, string, []byte, []byte) {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: begin, NotAfter: end, IPAddresses: []net.IP{ip}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, e := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	keyDER, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		t.Fatal(e)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "selected-certificate.pem"), filepath.Join(dir, "selected-secret-key.pem")
	if e = os.WriteFile(certPath, certPEM, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(keyPath, keyPEM, 0600); e != nil {
		t.Fatal(e)
	}
	return certPath, keyPath, certPEM, der
}
func TestPreparedBrowserTLSIdentityGuardsAndNoPathReopen(t *testing.T) {
	now := time.Now()
	cert, key, certPEM, der := makeIdentityFixture(t, net.ParseIP("127.0.0.1"), now.Add(-time.Minute), now.Add(5*time.Minute))
	for _, bad := range []string{"0.0.0.0:0", "[::]:0", "8.8.8.8:0", "1.1.1.1:443", "example.org:443", "127.0.0.1:65536", "127.0.0.1:-1", "127.0.0.1:00"} {
		if _, e := PrivateBindAddress(bad); e == nil {
			t.Fatalf("accepted unsafe address %q", bad)
		}
		if _, e := PrepareTLSIdentity(t.Context(), bad, cert, key); e == nil {
			t.Fatalf("prepared an unsafe identity %q", bad)
		}
	}
	unassigned := netip.MustParseAddr("10.254.253.252")
	if !assignedBrowserIP(unassigned) {
		if _, e := PrivateBindAddress("10.254.253.252:0"); e == nil {
			t.Fatal("accepted unassigned private IP")
		}
	}
	link := filepath.Join(t.TempDir(), "key-link.pem")
	if e := os.Symlink(key, link); e == nil {
		if _, e = PrepareTLSIdentity(t.Context(), "127.0.0.1:0", cert, link); e == nil {
			t.Fatal("accepted symlink credential path")
		}
	}
	badCert, badKey, _, _ := makeIdentityFixture(t, net.ParseIP("127.0.0.2"), now.Add(-time.Minute), now.Add(time.Minute))
	if _, e := PrepareTLSIdentity(t.Context(), "127.0.0.1:0", badCert, badKey); e == nil {
		t.Fatal("accepted wrong SAN")
	}
	expiredCert, expiredKey, _, _ := makeIdentityFixture(t, net.ParseIP("127.0.0.1"), now.Add(-2*time.Minute), now.Add(-time.Minute))
	if _, e := PrepareTLSIdentity(t.Context(), "127.0.0.1:0", expiredCert, expiredKey); e == nil {
		t.Fatal("accepted expired certificate")
	}
	if _, e := PrepareTLSIdentity(t.Context(), "127.0.0.1:0", cert, badKey); e == nil {
		t.Fatal("accepted mismatched private key")
	}
	if _, e := PrepareTLSIdentity(t.Context(), "127.0.0.1:0", "relative.pem", key); e == nil {
		t.Fatal("accepted relative path")
	}
	bigPath := filepath.Join(t.TempDir(), "large.key")
	f, e := os.Create(bigPath)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Truncate(tlsPEMMax + 1); e != nil {
		t.Fatal(e)
	}
	f.Close()
	if _, e = PrepareTLSIdentity(t.Context(), "127.0.0.1:0", cert, bigPath); e == nil {
		t.Fatal("accepted oversized key input")
	}
	i, e := PrepareTLSIdentity(t.Context(), "127.0.0.1:0", cert, key)
	if e != nil {
		t.Fatal(e)
	}
	digest := sha256.Sum256(der)
	if i.Address() != "127.0.0.1:0" || i.SAN() != "127.0.0.1" || i.Fingerprint() != hex.EncodeToString(digest[:]) || !i.Expires().After(now) {
		t.Fatal("incorrect reviewed identity")
	}
	raw, e := json.Marshal(i)
	if e != nil || string(raw) != "null" || fmt.Sprintf("%+v", i) != "[prepared browser TLS identity]" {
		t.Fatal("identity disclosure")
	}
	if e = os.WriteFile(cert, []byte("replaced certificate"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(key, []byte("replaced key"), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	urlCh, done := make(chan string, 1), make(chan error, 1)
	go func() {
		done <- ServeContentWithIdentity(ctx, ShareContent{Text: "<literal>"}, i, func(link, upload string) error {
			if upload != "" {
				t.Error("unexpected upload")
			}
			urlCh <- link
			return nil
		})
	}()
	var u string
	select {
	case u = <-urlCh:
	case e = <-done:
		t.Fatal(e)
	case <-time.After(3 * time.Second):
		t.Fatal("listener not available")
	}
	if !strings.HasPrefix(u, "https://127.0.0.1:") {
		t.Fatal("wrong protocol/bind")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("fixture cert")
	}
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}}
	resp, e := client.Get(u)
	if e != nil {
		t.Fatal(e)
	}
	body, e := io.ReadAll(resp.Body)
	resp.Body.Close()
	if e != nil || resp.StatusCode != 200 || resp.TLS.Version != tls.VersionTLS13 || !strings.Contains(string(body), "&lt;literal&gt;") || resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("TLS content or guard mismatch")
	}
	untrusted := http.Client{Timeout: 2 * time.Second}
	if r, e := untrusted.Get(u); e == nil {
		r.Body.Close()
		t.Fatal("test certificate silently trusted")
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
	if r, e := client.Get(u); e == nil {
		r.Body.Close()
		t.Fatal("listener stayed active")
	}
	// Revalidate immediately before listening; cannot use a stale prepared identity.
	i.notAfter = time.Now().Add(-time.Second)
	if e = ServeContentWithIdentity(t.Context(), ShareContent{Text: "must not serve"}, i, func(string, string) error { t.Fatal("expired identity published"); return nil }); e == nil {
		t.Fatal("expired identity served")
	}
}
