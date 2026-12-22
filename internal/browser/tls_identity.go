package browser

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const tlsPEMMax = 1 << 20

var cgnatRange = netip.MustParsePrefix("100.64.0.0/10")

// TLSIdentity is an opaque in-memory TLS identity bound to one specifically
// selected local private IP and port. Paths and key bytes cannot be retrieved
// or serialized, and serving never reopens the selected files.
type TLSIdentity struct {
	bind                string
	ip                  netip.Addr
	cert                tls.Certificate
	fingerprint         string
	notBefore, notAfter time.Time
}

func (TLSIdentity) Format(w fmt.State, _ rune) {
	_, _ = io.WriteString(w, "[prepared browser TLS identity]")
}
func (TLSIdentity) MarshalJSON() ([]byte, error) { return []byte("null"), nil }
func (i *TLSIdentity) Address() string {
	if i == nil {
		return ""
	}
	return i.bind
}
func (i *TLSIdentity) SAN() string {
	if i == nil {
		return ""
	}
	return i.ip.String()
}
func (i *TLSIdentity) Fingerprint() string {
	if i == nil {
		return ""
	}
	return i.fingerprint
}
func (i *TLSIdentity) Expires() time.Time {
	if i == nil {
		return time.Time{}
	}
	return i.notAfter
}

func privateBrowserIP(ip netip.Addr) bool {
	return ip.IsValid() && ip.Zone() == "" && (ip.IsPrivate() || ip.IsLoopback() || cgnatRange.Contains(ip))
}
func assignedBrowserIP(ip netip.Addr) bool {
	// Canonical loopback is never reachable beyond this device. A later exact
	// socket bind fails if unavailable. Restricted namespaces may forbid
	// interface enumeration; that must NOT permit a nonloopback fallback.
	if ip == netip.MustParseAddr("127.0.0.1") || ip == netip.IPv6Loopback() {
		return true
	}

	ifaces, e := net.Interfaces()
	if e != nil {
		return false
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, e := iface.Addrs()
		if e != nil {
			continue
		}
		for _, a := range addresses {
			var raw net.IP
			switch v := a.(type) {
			case *net.IPNet:
				raw = v.IP
			case *net.IPAddr:
				raw = v.IP
			}
			if v, ok := netip.AddrFromSlice(raw); ok && v.Unmap() == ip {
				return true
			}
		}
	}
	return false
}

// PrivateBindAddress canonicalizes a specifically assigned up-interface
// address. No DNS, discovery, connection or listener is involved.
func PrivateBindAddress(raw string) (string, error) {
	fail := errors.New("choose an assigned private or loopback IP and port (0 for an ephemeral port)")
	host, port, e := net.SplitHostPort(raw)
	if e != nil {
		return "", fail
	}
	ip, e := netip.ParseAddr(host)
	if e != nil || ip.Zone() != "" {
		return "", fail
	}
	ip = ip.Unmap()
	n, e := strconv.Atoi(port)
	if e != nil || n < 0 || n > 65535 || strconv.Itoa(n) != port || !privateBrowserIP(ip) || !assignedBrowserIP(ip) {
		return "", fail
	}
	return net.JoinHostPort(ip.String(), port), nil
}
func readTLSPEM(ctx context.Context, path string) ([]byte, error) {
	fail := errors.New("could not read a selected local TLS identity file")
	if ctx.Err() != nil || path == "" || len(path) > 4096 || !utf8.ValidString(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\x00\r\n") || runtime.GOOS == "windows" && strings.HasPrefix(path, `\\`) {
		return nil, fail
	}
	before, e := os.Lstat(path)
	if e != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > tlsPEMMax {
		return nil, fail
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, fail
	}
	defer f.Close()
	actual, e := f.Stat()
	current, ce := os.Lstat(path)
	same := func(a, b os.FileInfo) bool {
		return a != nil && b != nil && a.Mode().IsRegular() && b.Mode().IsRegular() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
	}
	if e != nil || ce != nil || !same(before, actual) || !same(actual, current) {
		return nil, fail
	}
	data := make([]byte, int(actual.Size()))
	for n := 0; n < len(data); {
		if ctx.Err() != nil {
			clear(data)
			return nil, fail
		}
		got, e := io.ReadFull(f, data[n:min(n+64<<10, len(data))])
		if e != nil {
			clear(data)
			return nil, fail
		}
		n += got
	}
	after, e := f.Stat()
	if e != nil || !same(actual, after) || ctx.Err() != nil {
		clear(data)
		return nil, fail
	}
	return data, nil
}
func PrepareTLSIdentity(ctx context.Context, bind, certPath, keyPath string) (*TLSIdentity, error) {
	fail := errors.New("selected TLS certificate/key do not form a currently valid identity for the chosen IP")
	canonical, e := PrivateBindAddress(bind)
	if e != nil {
		return nil, e
	}
	host, _, _ := net.SplitHostPort(canonical)
	ip, e := netip.ParseAddr(host)
	if e != nil {
		return nil, fail
	}
	certPEM, e := readTLSPEM(ctx, certPath)
	if e != nil {
		return nil, e
	}
	defer clear(certPEM)
	keyPEM, e := readTLSPEM(ctx, keyPath)
	if e != nil {
		return nil, e
	}
	defer clear(keyPEM)
	pair, e := tls.X509KeyPair(certPEM, keyPEM)
	if e != nil || len(pair.Certificate) == 0 || ctx.Err() != nil {
		return nil, fail
	}
	leaf, e := x509.ParseCertificate(pair.Certificate[0])
	if e != nil || leaf.VerifyHostname(ip.String()) != nil {
		return nil, fail
	}
	now := time.Now()
	// All supplied certificates must be valid in time. Recipient trust
	// verification remains entirely independent; this is not a CA install.
	notBefore, notAfter := leaf.NotBefore, leaf.NotAfter
	for _, raw := range pair.Certificate {
		cert, e := x509.ParseCertificate(raw)
		if e != nil || now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) {
			return nil, fail
		}
		if cert.NotBefore.After(notBefore) {
			notBefore = cert.NotBefore
		}
		if cert.NotAfter.Before(notAfter) {
			notAfter = cert.NotAfter
		}
	}
	fingerprint := sha256.Sum256(pair.Certificate[0])
	i := &TLSIdentity{bind: canonical, ip: ip, cert: pair, fingerprint: hex.EncodeToString(fingerprint[:]), notBefore: notBefore, notAfter: notAfter}
	if !i.validNow() {
		return nil, fail
	}
	return i, nil
}
func (i *TLSIdentity) validNow() bool {
	if i == nil || len(i.cert.Certificate) == 0 || i.cert.PrivateKey == nil || time.Now().Before(i.notBefore) || !time.Now().Before(i.notAfter) {
		return false
	}
	canonical, e := PrivateBindAddress(i.bind)
	return e == nil && canonical == i.bind
}
