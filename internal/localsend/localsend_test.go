package localsend

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testCert(t *testing.T, cn string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func startTestServer(t *testing.T, addr string, cert tls.Certificate, cfg ServerConfig) (netip.Addr, int, *Server, *http.Server) {
	t.Helper()
	srv := NewServer(cfg)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{
		Handler:   srv,
		TLSConfig: TLSConfig(cert),
	}
	go func() { _ = hs.ServeTLS(ln, "", "") }()
	t.Cleanup(func() {
		srv.CancelAll()
		_ = hs.Close()
		_ = ln.Close()
	})
	ta := ln.Addr().(*net.TCPAddr)
	ip, _ := netip.AddrFromSlice(ta.IP)
	return ip.Unmap(), ta.Port, srv, hs
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func memStore(stored *map[string][]byte, mu *sync.Mutex) func(context.Context, IncomingRequest, IncomingFile, *LimitedHashReader) (StoredFileResult, error) {
	return func(ctx context.Context, _ IncomingRequest, f IncomingFile, r *LimitedHashReader) (StoredFileResult, error) {
		data, err := io.ReadAll(r)
		if err != nil {
			return StoredFileResult{}, err
		}
		if err := r.Verify(); err != nil {
			return StoredFileResult{}, err
		}
		key := f.Name
		if f.Relative != "" {
			key = f.Relative
		}
		mu.Lock()
		(*stored)[key] = data
		mu.Unlock()
		return StoredFileResult{StoredName: f.Name, StoredPath: key}, nil
	}
}

func testDevice(addr netip.Addr, port int, cert tls.Certificate, alias string) Device {
	fp, _ := NormalizeFingerprint(CertFingerprint(cert.Certificate[0]))
	return Device{
		ID:          deviceIDFor(addr, port, fp),
		Alias:       alias,
		Address:     FormatHostPort(addr, port),
		Addr:        addr,
		Port:        port,
		Protocol:    "https",
		DeviceType:  "computer",
		Fingerprint: fp,
	}
}

func TestSanitizeAndPathTricks(t *testing.T) {
	rejected := []string{
		"",
		"..",
		"../secret.txt",
		"a/../../secret.txt",
		"/etc/passwd",
		`C:\Windows\win.ini`,
		"C:/Windows/win.ini",
		`folder\file.txt`,
		"bad\x00name.txt",
		"a//b.txt",
		"./a.txt",
		string([]byte{0xff, 0xfe}),
		strings.Repeat("d/", 30) + "file.txt",
	}
	for _, raw := range rejected {
		if _, _, ok := ParseIncomingFileName(raw); ok {
			t.Errorf("expected rejection for %q", raw)
		}
	}

	// Reserved Windows names and 4 KB names are sanitized into safe names.
	for _, tc := range []string{"CON", "PRN", "AUX", "NUL.txt", "COM1.log", "LPT3", "trailing. ", "bad\u202ename.txt", "a\tb\nc.txt"} {
		name, rel, ok := ParseIncomingFileName(tc)
		if !ok || !IsSafeName(name) || rel != "" {
			t.Fatalf("sanitize %q -> name=%q rel=%q ok=%v", tc, name, rel, ok)
		}
	}

	longWithExt := strings.Repeat("a", 4096) + ".txt"
	name, rel, ok := ParseIncomingFileName(longWithExt)
	if !ok || !IsSafeName(name) || !strings.HasSuffix(name, ".txt") || len(name) > MaxFileNameBytes || rel != "" {
		t.Fatalf("4KB name -> name=%q len=%d rel=%q ok=%v", name, len(name), rel, ok)
	}

	longNoExt := strings.Repeat("é", 2500)
	name, _, ok = ParseIncomingFileName(longNoExt)
	if !ok || !IsSafeName(name) || len(name) > MaxFileNameBytes {
		t.Fatalf("4KB utf8 name -> name=%q len=%d ok=%v", name, len(name), ok)
	}

	// Flattened LocalSend folder paths are preserved with safe segments.
	name, rel, ok = ParseIncomingFileName("Photos/2026/CON.jpg")
	if !ok || name != "_CON.jpg" || rel != "Photos/2026/_CON.jpg" {
		t.Fatalf("folder path -> name=%q rel=%q ok=%v", name, rel, ok)
	}

	// Duplicate deduplication in a batch.
	taken := map[string]struct{}{}
	n1, r1 := DeduplicatePath(taken, "report.pdf", "")
	n2, r2 := DeduplicatePath(taken, "report.pdf", "")
	n3, r3 := DeduplicatePath(taken, "report.pdf", "")
	if n1 != "report.pdf" || n2 != "report (1).pdf" || n3 != "report (2).pdf" || r1 != "" || r2 != "" || r3 != "" {
		t.Fatalf("dedup flat got %q %q %q", n1, n2, n3)
	}
	f1, rf1 := DeduplicatePath(taken, "a.txt", "dir/a.txt")
	f2, rf2 := DeduplicatePath(taken, "a.txt", "dir/a.txt")
	if f1 != "a.txt" || rf1 != "dir/a.txt" || f2 != "a (1).txt" || rf2 != "dir/a (1).txt" {
		t.Fatalf("dedup rel got (%q,%q) (%q,%q)", f1, rf1, f2, rf2)
	}

	if got := SanitizeAlias("\x00\u202eAlice\n\t "); got != "Alice" {
		t.Fatalf("alias got %q", got)
	}
	if got := SanitizeAlias("   \x00  "); got != "LocalSend Device" {
		t.Fatalf("empty alias got %q", got)
	}
}

func TestRoundTripFilesFolderAndText(t *testing.T) {
	srvCert := testCert(t, "receiver")
	cliCert := testCert(t, "sender")
	var mu sync.Mutex
	stored := map[string][]byte{}
	var seenReq IncomingRequest

	ip, port, _, _ := startTestServer(t, "127.0.0.1:0", srvCert, ServerConfig{
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "Receiver", Fingerprint: CertFingerprint(srvCert.Certificate[0]), Port: 53317, Protocol: "https"}
			},
			RequestApproval: func(_ context.Context, req IncomingRequest) (bool, error) {
				mu.Lock()
				seenReq = req
				mu.Unlock()
				return true, nil
			},
			StoreFile: memStore(&stored, &mu),
		},
	})

	client := NewClient(ClientConfig{
		AllowLoopback: true,
		SelfInfo: func() DeviceInfo {
			return DeviceInfo{Alias: "Sender", Fingerprint: CertFingerprint(cliCert.Certificate[0]), Port: 53317, Protocol: "https"}
		},
	})
	dev := testDevice(ip, port, srvCert, "Receiver")

	// Send folder with nested files + empty file + multiple direct files.
	tmp := t.TempDir()
	folder := filepath.Join(tmp, "album")
	if err := os.MkdirAll(filepath.Join(folder, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "one.txt"), []byte("hello one"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "sub", "two.bin"), bytes.Repeat([]byte{7}, 50000), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "empty.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	var states []SendState
	var stateMu sync.Mutex
	err := client.Send(context.Background(), dev, SendRequest{Paths: []string{folder}}, func(p SendProgress) {
		stateMu.Lock()
		if len(states) == 0 || states[len(states)-1] != p.State {
			states = append(states, p.State)
		}
		stateMu.Unlock()
	})
	if err != nil {
		t.Fatalf("folder send failed: %v", err)
	}
	mu.Lock()
	if string(stored["album/one.txt"]) != "hello one" || len(stored["album/sub/two.bin"]) != 50000 || len(stored["album/empty.txt"]) != 0 {
		t.Fatalf("unexpected stored folder contents: %v", stored)
	}
	if seenReq.SenderAlias != "Sender" {
		t.Fatalf("unexpected sender alias: %q", seenReq.SenderAlias)
	}
	mu.Unlock()
	stateMu.Lock()
	if len(states) < 3 || states[0] != StateWaiting || states[len(states)-1] != StateDone {
		t.Fatalf("unexpected state progression: %v", states)
	}
	stateMu.Unlock()

	// Send text message.
	err = client.Send(context.Background(), dev, SendRequest{Text: "hi from medrop"}, nil)
	if err != nil {
		t.Fatalf("text send failed: %v", err)
	}
	mu.Lock()
	if string(stored["message.txt"]) != "hi from medrop" || seenReq.Kind != "text" {
		t.Fatalf("unexpected text receive: %q kind=%q", stored["message.txt"], seenReq.Kind)
	}
	mu.Unlock()
}

func TestIPv6Loopback(t *testing.T) {
	srvCert := testCert(t, "v6-receiver")
	var mu sync.Mutex
	stored := map[string][]byte{}
	ip, port, _, _ := startTestServer(t, "[::1]:0", srvCert, ServerConfig{
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "V6", Fingerprint: CertFingerprint(srvCert.Certificate[0]), Port: 53317, Protocol: "https"}
			},
			RequestApproval: func(_ context.Context, _ IncomingRequest) (bool, error) { return true, nil },
			StoreFile:       memStore(&stored, &mu),
		},
	})
	if !ip.Is6() {
		t.Fatalf("expected IPv6 loopback, got %v", ip)
	}
	client := NewClient(ClientConfig{AllowLoopback: true})
	dev := testDevice(ip, port, srvCert, "V6")

	fetched, err := client.FetchInfo(context.Background(), ip, port, dev.Fingerprint)
	if err != nil || fetched.Alias != "V6" {
		t.Fatalf("IPv6 FetchInfo failed: %v %+v", err, fetched)
	}
	if err := client.Send(context.Background(), dev, SendRequest{Text: "ipv6 works"}, nil); err != nil {
		t.Fatalf("IPv6 send failed: %v", err)
	}
	mu.Lock()
	if string(stored["message.txt"]) != "ipv6 works" {
		t.Fatalf("IPv6 stored=%q", stored["message.txt"])
	}
	mu.Unlock()
}

func TestSendFailurePaths(t *testing.T) {
	cert1 := testCert(t, "peer1")
	cert2 := testCert(t, "peer2")
	client := NewClient(ClientConfig{AllowLoopback: true, PrepareTimeout: 200 * time.Millisecond})

	// 1. Plain HTTP peer rejected.
	httpDev := testDevice(netip.MustParseAddr("127.0.0.1"), 53317, cert1, "Plain")
	httpDev.Protocol = "http"
	var last SendProgress
	if err := client.Send(context.Background(), httpDev, SendRequest{Text: "x"}, func(p SendProgress) { last = p }); !errors.Is(err, ErrPlainHTTP) || last.State != StateFailed {
		t.Fatalf("plain HTTP: err=%v state=%s", err, last.State)
	}

	// 2. Wrong fingerprint initially.
	ip, port, _, _ := startTestServer(t, "127.0.0.1:0", cert1, ServerConfig{
		AllowLoopback: true,
		Hooks:         Hooks{CanAnnounce: func() bool { return true }},
	})
	wrongDev := testDevice(ip, port, cert2, "Wrong")
	if err := client.Send(context.Background(), wrongDev, SendRequest{Text: "x"}, func(p SendProgress) { last = p }); !errors.Is(err, ErrIdentityChanged) || last.State != StateFailed {
		t.Fatalf("wrong fingerprint: err=%v state=%s", err, last.State)
	}

	// 3. PIN required (401) shown as plain error.
	pinLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	pinSrv := &http.Server{
		TLSConfig: TLSConfig(cert1),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "pin", http.StatusUnauthorized)
		}),
	}
	go func() { _ = pinSrv.ServeTLS(pinLn, "", "") }()
	defer pinSrv.Close()
	ta := pinLn.Addr().(*net.TCPAddr)
	pinDev := testDevice(netip.MustParseAddr("127.0.0.1"), ta.Port, cert1, "PIN")
	if err := client.Send(context.Background(), pinDev, SendRequest{Text: "x"}, func(p SendProgress) { last = p }); !errors.Is(err, ErrPINRequired) || last.State != StateFailed || last.Error != ErrPINRequired.Error() {
		t.Fatalf("PIN: err=%v last=%+v", err, last)
	}

	// 4. Declined (403).
	decIP, decPort, _, _ := startTestServer(t, "127.0.0.1:0", cert1, ServerConfig{
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce:     func() bool { return true },
			RequestApproval: func(_ context.Context, _ IncomingRequest) (bool, error) { return false, nil },
		},
	})
	decDev := testDevice(decIP, decPort, cert1, "Dec")
	if err := client.Send(context.Background(), decDev, SendRequest{Text: "x"}, func(p SendProgress) { last = p }); !errors.Is(err, ErrDeclined) || last.State != StateDeclined {
		t.Fatalf("decline: err=%v state=%s", err, last.State)
	}

	// 5. Timeout (receiver never answers).
	toIP, toPort, _, _ := startTestServer(t, "127.0.0.1:0", cert1, ServerConfig{
		AllowLoopback:   true,
		ApprovalTimeout: 100 * time.Millisecond,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			RequestApproval: func(ctx context.Context, _ IncomingRequest) (bool, error) {
				<-ctx.Done()
				return false, ctx.Err()
			},
		},
	})
	toDev := testDevice(toIP, toPort, cert1, "TO")
	if err := client.Send(context.Background(), toDev, SendRequest{Text: "x"}, func(p SendProgress) { last = p }); err == nil || last.State != StateFailed {
		t.Fatalf("timeout: err=%v state=%s", err, last.State)
	}

	// 6. Cancel by sender midway (during upload) sends /cancel to receiver.
	var cancelled atomic.Bool
	cancelLn, _ := net.Listen("tcp", "127.0.0.1:0")
	uploadStarted := make(chan struct{})
	cancelSrv := &http.Server{
		TLSConfig: TLSConfig(cert1),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case PathPrepareUpload:
				var req PrepareUploadRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				files := map[string]string{}
				for k := range req.Files {
					files[k] = "tok1"
				}
				writeJSON(w, 200, PrepareUploadResponse{SessionID: "sess1", Files: files})
			case PathUpload:
				close(uploadStarted)
				<-r.Context().Done()
			case PathCancel:
				cancelled.Store(true)
				w.WriteHeader(200)
			}
		}),
	}
	go func() { _ = cancelSrv.ServeTLS(cancelLn, "", "") }()
	defer cancelSrv.Close()
	cDev := testDevice(netip.MustParseAddr("127.0.0.1"), cancelLn.Addr().(*net.TCPAddr).Port, cert1, "Cancel")
	cctx, stopSend := context.WithCancel(context.Background())
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- client.Send(cctx, cDev, SendRequest{Text: "cancel me"}, func(p SendProgress) { last = p })
	}()
	<-uploadStarted
	stopSend()
	if err := <-doneCh; !errors.Is(err, ErrCancelled) || !cancelled.Load() {
		t.Fatalf("sender cancel: err=%v cancelEndpointHit=%v", err, cancelled.Load())
	}

	// 7. Certificate changes midway between prepare-upload and upload.
	var useSecondCert atomic.Bool
	swapLn, _ := net.Listen("tcp", "127.0.0.1:0")
	var swapCancelled atomic.Bool
	swapSrv := &http.Server{
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
				if useSecondCert.Load() {
					return &cert2, nil
				}
				return &cert1, nil
			},
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case PathPrepareUpload:
				var req PrepareUploadRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				files := map[string]string{}
				for k := range req.Files {
					files[k] = "tok-swap"
				}
				useSecondCert.Store(true) // swap cert before upload TLS handshake
				writeJSON(w, 200, PrepareUploadResponse{SessionID: "sess-swap", Files: files})
			case PathUpload:
				t.Errorf("upload should never reach server after cert swap")
				w.WriteHeader(200)
			case PathCancel:
				swapCancelled.Store(true)
				w.WriteHeader(200)
			}
		}),
	}
	go func() { _ = swapSrv.ServeTLS(swapLn, "", "") }()
	defer swapSrv.Close()
	swapDev := testDevice(netip.MustParseAddr("127.0.0.1"), swapLn.Addr().(*net.TCPAddr).Port, cert1, "Swap")
	err = client.Send(context.Background(), swapDev, SendRequest{Text: "sensitive"}, func(p SendProgress) { last = p })
	if !errors.Is(err, ErrIdentityChanged) || last.State != StateFailed {
		t.Fatalf("cert swap midway: err=%v state=%s", err, last.State)
	}

	// 8. Receiver declines/aborts midway on upload.
	midLn, _ := net.Listen("tcp", "127.0.0.1:0")
	midSrv := &http.Server{
		TLSConfig: TLSConfig(cert1),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case PathPrepareUpload:
				var req PrepareUploadRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				files := map[string]string{}
				for k := range req.Files {
					files[k] = "tok-mid"
				}
				writeJSON(w, 200, PrepareUploadResponse{SessionID: "sess-mid", Files: files})
			case PathUpload:
				http.Error(w, "aborted", http.StatusForbidden)
			case PathCancel:
				w.WriteHeader(200)
			}
		}),
	}
	go func() { _ = midSrv.ServeTLS(midLn, "", "") }()
	defer midSrv.Close()
	midDev := testDevice(netip.MustParseAddr("127.0.0.1"), midLn.Addr().(*net.TCPAddr).Port, cert1, "Mid")
	if err := client.Send(context.Background(), midDev, SendRequest{Text: "abort"}, func(p SendProgress) { last = p }); err == nil || last.State != StateFailed {
		t.Fatalf("receiver mid cancel: err=%v state=%s", err, last.State)
	}
}

func TestReceiveFailurePathsAndLimits(t *testing.T) {
	srvCert := testCert(t, "strict-recv")
	var diskFull atomic.Bool
	var canAnnounce atomic.Bool
	canAnnounce.Store(true)
	var mu sync.Mutex
	stored := map[string][]byte{}
	blockApproval := make(chan struct{})
	inApproval := make(chan struct{}, 4)
	var holdApproval atomic.Bool

	ip, port, srv, _ := startTestServer(t, "127.0.0.1:0", srvCert, ServerConfig{
		AllowLoopback:   true,
		IdleTimeout:     150 * time.Millisecond,
		ApprovalTimeout: 5 * time.Second,
		Hooks: Hooks{
			CanAnnounce: func() bool { return canAnnounce.Load() },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "Strict", Fingerprint: CertFingerprint(srvCert.Certificate[0]), Port: 53317, Protocol: "https"}
			},
			CheckSpace: func(int64) error {
				if diskFull.Load() {
					return ErrInsufficientSpace
				}
				return nil
			},
			RequestApproval: func(ctx context.Context, _ IncomingRequest) (bool, error) {
				if holdApproval.Load() {
					inApproval <- struct{}{}
					select {
					case <-blockApproval:
						return false, nil
					case <-ctx.Done():
						return false, ctx.Err()
					}
				}
				return true, nil
			},
			StoreFile: memStore(&stored, &mu),
		},
	})
	hc := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		Timeout:   5 * time.Second,
	}
	baseURL := "https://" + FormatHostPort(ip, port)

	postPrepare := func(files map[string]FileMeta) (*http.Response, error) {
		body, _ := json.Marshal(PrepareUploadRequest{
			Info:  DeviceInfo{Alias: "BadSender", Version: "2.1", Protocol: "https", Fingerprint: strings.Repeat("a", 64)},
			Files: files,
		})
		return hc.Post(baseURL+PathPrepareUpload, "application/json", bytes.NewReader(body))
	}

	// Plain HTTP to HTTPS server fails.
	plainResp, err := http.Get("http://" + FormatHostPort(ip, port) + PathInfo)
	if err == nil {
		plainResp.Body.Close()
		if plainResp.StatusCode == 200 {
			t.Fatal("plain HTTP /info must not return 200")
		}
	}

	// Path tricks rejected with 400.
	for _, trick := range []string{"../evil.txt", "/etc/passwd", `a\b.txt`, "C:/x.txt", "x\x00y"} {
		resp, err := postPrepare(map[string]FileMeta{"f1": {ID: "f1", FileName: trick, Size: 3, FileType: "text/plain"}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("path trick %q: want 400, got %d", trick, resp.StatusCode)
		}
	}

	// Disk full -> 507.
	diskFull.Store(true)
	resp, err := postPrepare(map[string]FileMeta{"f1": {ID: "f1", FileName: "big.bin", Size: 100, FileType: "application/octet-stream"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusInsufficientStorage {
		t.Fatalf("disk full: want 507, got %d", resp.StatusCode)
	}
	diskFull.Store(false)

	// Sender lies about size (too large & too small), bad checksum, invalid token.
	content := []byte("hello world")
	resp, err = postPrepare(map[string]FileMeta{
		"over":  {ID: "over", FileName: "CON.txt", Size: 5, FileType: "text/plain"},
		"under": {ID: "under", FileName: strings.Repeat("x", 4096) + ".log", Size: 20, FileType: "text/plain"},
		"bad":   {ID: "bad", FileName: "dup.txt", Size: int64(len(content)), FileType: "text/plain", SHA256: shaHex([]byte("other"))},
		"dup2":  {ID: "dup2", FileName: "dup.txt", Size: 2, FileType: "text/plain"},
	})
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("prepare valid+tricky batch: err=%v resp=%+v", err, resp)
	}
	var pr PrepareUploadResponse
	_ = json.NewDecoder(resp.Body).Decode(&pr)
	resp.Body.Close()

	// Invalid token -> 403.
	upURL := func(fid, tok string) string {
		q := url.Values{"sessionId": {pr.SessionID}, "fileId": {fid}, "token": {tok}}
		return baseURL + PathUpload + "?" + q.Encode()
	}
	r, _ := hc.Post(upURL("over", "wrong-token"), "application/octet-stream", bytes.NewReader([]byte("12345")))
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("bad token: want 403, got %d", r.StatusCode)
	}

	// Oversized (chunked, bypassing Content-Length).
	r, _ = hc.Post(upURL("over", pr.Files["over"]), "application/octet-stream", io.NopCloser(bytes.NewReader([]byte("123456789"))))
	r.Body.Close()
	if r.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized: want 413, got %d", r.StatusCode)
	}

	// Undersized.
	r, _ = hc.Post(upURL("under", pr.Files["under"]), "application/octet-stream", bytes.NewReader([]byte("short")))
	r.Body.Close()
	if r.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("undersized: want 422, got %d", r.StatusCode)
	}

	// Bad checksum.
	r, _ = hc.Post(upURL("bad", pr.Files["bad"]), "application/octet-stream", bytes.NewReader(content))
	r.Body.Close()
	if r.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("bad checksum: want 422, got %d", r.StatusCode)
	}

	// Duplicate valid file succeeds.
	r, _ = hc.Post(upURL("dup2", pr.Files["dup2"]), "application/octet-stream", bytes.NewReader([]byte("ok")))
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("dup2: want 200, got %d", r.StatusCode)
	}

	// Stalled upload hits idle timeout.
	prReader, pw := io.Pipe()
	go func() {
		defer pw.Close()
		time.Sleep(400 * time.Millisecond)
	}()
	stalledReq, _ := http.NewRequest(http.MethodPost, upURL("under", pr.Files["under"]), prReader)
	stalledReq.ContentLength = 20
	r, err = hc.Do(stalledReq)
	if err == nil {
		r.Body.Close()
		if r.StatusCode != http.StatusRequestTimeout {
			t.Fatalf("stalled upload: want 408, got %d", r.StatusCode)
		}
	}

	// One open question per sender -> second prepare gets 409.
	holdApproval.Store(true)
	errCh := make(chan error, 1)
	go func() {
		r1, e := postPrepare(map[string]FileMeta{"a": {ID: "a", FileName: "a.txt", Size: 1, FileType: "text/plain"}})
		if r1 != nil {
			r1.Body.Close()
		}
		errCh <- e
	}()
	<-inApproval
	r2, err := postPrepare(map[string]FileMeta{"b": {ID: "b", FileName: "b.txt", Size: 1, FileType: "text/plain"}})
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != http.StatusConflict {
		t.Fatalf("second open question: want 409, got %d", r2.StatusCode)
	}
	close(blockApproval)
	<-errCh
	holdApproval.Store(false)

	// CanAnnounce false -> refuses /info, /register, /prepare-upload.
	canAnnounce.Store(false)
	srv.CancelAll()
	rInfo, err := hc.Get(baseURL + PathInfo)
	if err != nil {
		t.Fatal(err)
	}
	rInfo.Body.Close()
	if rInfo.StatusCode != http.StatusForbidden {
		t.Fatalf("hidden /info: want 403, got %d", rInfo.StatusCode)
	}
}

func TestRateLimitAndSessionCap(t *testing.T) {
	srvCert := testCert(t, "rl-recv")
	ip, port, _, _ := startTestServer(t, "127.0.0.1:0", srvCert, ServerConfig{
		AllowLoopback:    true,
		InfoRateLimit:    2,
		PrepareRateLimit: 20,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "RL", Fingerprint: CertFingerprint(srvCert.Certificate[0])}
			},
		},
	})
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	urlInfo := "https://" + FormatHostPort(ip, port) + PathInfo
	for i := 0; i < 2; i++ {
		r, err := hc.Get(urlInfo)
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("info %d: err=%v resp=%+v", i, err, r)
		}
		r.Body.Close()
	}
	r, err := hc.Get(urlInfo)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("info rate limit: want 429, got %d", r.StatusCode)
	}
}

// Apps drop the whole list of requests when one path in it is over the limit.
func TestRenamedTwinKeepsThePathLimit(t *testing.T) {
	cert := testCert(t, "long-recv")
	var asked []IncomingFile
	ip, port, _, _ := startTestServer(t, "127.0.0.1:0", cert, ServerConfig{AllowLoopback: true, Hooks: Hooks{
		CanAnnounce: func() bool { return true },
		SelfInfo:    func() DeviceInfo { return DeviceInfo{Alias: "Long"} },
		RequestApproval: func(_ context.Context, r IncomingRequest) (bool, error) {
			asked = r.Files
			return false, nil
		},
	}})
	dir := strings.Repeat(strings.Repeat("d", 203)+"/", 5)[:1010]
	name := dir + "/x.txt"
	if name = strings.Repeat("e", MaxRelativeBytes-len(name)) + name; len(name) != MaxRelativeBytes {
		t.Fatal(len(name))
	}
	body, _ := json.Marshal(PrepareUploadRequest{
		Info:  DeviceInfo{Alias: "Stranger", Version: "2.1", Protocol: "https", Fingerprint: strings.Repeat("a", 64)},
		Files: map[string]FileMeta{"1": {ID: "1", FileName: name, Size: 1}, "2": {ID: "2", FileName: name, Size: 1}},
	})
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	r, err := hc.Post("https://"+FormatHostPort(ip, port)+PathPrepareUpload, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	for _, f := range asked {
		if len(f.Relative) > MaxRelativeBytes {
			t.Fatalf("asked with a path of %d bytes", len(f.Relative))
		}
	}
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d", r.StatusCode)
	}
}

func TestMaxSessionsAndPrepareCancel(t *testing.T) {
	srvCert := testCert(t, "cap-recv")
	release := make(chan struct{})
	entered := make(chan struct{}, MaxSessions+2)
	canceled := make(chan struct{}, 2)

	ip, port, _, _ := startTestServer(t, "127.0.0.1:0", srvCert, ServerConfig{
		AllowLoopback:    true,
		PrepareRateLimit: 50,
		ApprovalTimeout:  10 * time.Second,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "Cap", Fingerprint: CertFingerprint(srvCert.Certificate[0])}
			},
			RequestApproval: func(ctx context.Context, _ IncomingRequest) (bool, error) {
				entered <- struct{}{}
				select {
				case <-release:
					return false, nil
				case <-ctx.Done():
					canceled <- struct{}{}
					return false, ctx.Err()
				}
			},
		},
	})
	srvURL := "https://" + FormatHostPort(ip, port) + PathPrepareUpload
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}

	// Sender drops connection while waiting for approval -> RequestApproval context cancels.
	cctx, cancelReq := context.WithCancel(context.Background())
	body, _ := json.Marshal(PrepareUploadRequest{
		Info:  DeviceInfo{Alias: "Dropper", Version: "2.1", Protocol: "https", Fingerprint: strings.Repeat("a", 64)},
		Files: map[string]FileMeta{"f1": {ID: "f1", FileName: "wait.txt", Size: 1, FileType: "text/plain"}},
	})
	req, _ := http.NewRequestWithContext(cctx, http.MethodPost, srvURL, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	go func() {
		r, err := hc.Do(req)
		if err == nil {
			r.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("prepare-upload did not reach RequestApproval")
	}
	cancelReq()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("dropping prepare-upload did not cancel RequestApproval")
	}
	close(release)
}

func Test300FilesNotRateLimited(t *testing.T) {
	srvCert := testCert(t, "many-files")
	var mu sync.Mutex
	stored := map[string][]byte{}
	ip, port, _, _ := startTestServer(t, "127.0.0.1:0", srvCert, ServerConfig{
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "Many", Fingerprint: CertFingerprint(srvCert.Certificate[0])}
			},
			RequestApproval: func(_ context.Context, _ IncomingRequest) (bool, error) { return true, nil },
			StoreFile:       memStore(&stored, &mu),
		},
	})
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	baseURL := "https://" + FormatHostPort(ip, port)
	files := make(map[string]FileMeta, 300)
	for i := 0; i < 300; i++ {
		id := "f" + strings.Repeat("0", 3-len(itoa(i))) + itoa(i)
		files[id] = FileMeta{ID: id, FileName: "dir/" + id + ".txt", Size: 2, FileType: "text/plain"}
	}
	body, _ := json.Marshal(PrepareUploadRequest{
		Info:  DeviceInfo{Alias: "Batch", Version: "2.1", Protocol: "https", Fingerprint: strings.Repeat("a", 64)},
		Files: files,
	})
	resp, err := hc.Post(baseURL+PathPrepareUpload, "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("prepare 300 files: err=%v resp=%+v", err, resp)
	}
	var pr PrepareUploadResponse
	_ = json.NewDecoder(resp.Body).Decode(&pr)
	resp.Body.Close()

	for fid, tok := range pr.Files {
		q := url.Values{"sessionId": {pr.SessionID}, "fileId": {fid}, "token": {tok}}
		r, err := hc.Post(baseURL+PathUpload+"?"+q.Encode(), "application/octet-stream", bytes.NewReader([]byte("ok")))
		if err != nil {
			t.Fatalf("upload %s: %v", fid, err)
		}
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("upload %s: want 200, got %d", fid, r.StatusCode)
		}
	}
	mu.Lock()
	got := len(stored)
	mu.Unlock()
	if got != 300 {
		t.Fatalf("expected 300 stored files, got %d", got)
	}

	// Refused uploads (bad token) ARE still rate-limited.
	saw429 := false
	for i := 0; i < 80; i++ {
		q := url.Values{"sessionId": {pr.SessionID}, "fileId": {"f000"}, "token": {"bad"}}
		r, err := hc.Post(baseURL+PathUpload+"?"+q.Encode(), "application/octet-stream", bytes.NewReader([]byte("ok")))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode == http.StatusTooManyRequests {
			saw429 = true
			break
		}
	}
	if !saw429 {
		t.Fatal("expected refused uploads to be rate-limited with 429")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestLongSlowStreamDependsOnInactivityNotTotalTime(t *testing.T) {
	srvCert := testCert(t, "slow-stream")
	var mu sync.Mutex
	stored := map[string][]byte{}
	ip, port, _, _ := startTestServer(t, "127.0.0.1:0", srvCert, ServerConfig{
		AllowLoopback: true,
		IdleTimeout:   150 * time.Millisecond,
		SessionTTL:    180 * time.Millisecond,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "Slow", Fingerprint: CertFingerprint(srvCert.Certificate[0])}
			},
			RequestApproval: func(_ context.Context, _ IncomingRequest) (bool, error) { return true, nil },
			StoreFile:       memStore(&stored, &mu),
		},
	})
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	baseURL := "https://" + FormatHostPort(ip, port)

	// Server side: 10 chunks of 1 byte every 40ms (~400ms total, > 2x IdleTimeout and SessionTTL).
	const total = 10
	body, _ := json.Marshal(PrepareUploadRequest{
		Info:  DeviceInfo{Alias: "Steady", Version: "2.1", Protocol: "https", Fingerprint: strings.Repeat("b", 64)},
		Files: map[string]FileMeta{"s": {ID: "s", FileName: "steady.bin", Size: total, FileType: "application/octet-stream"}},
	})
	resp, err := hc.Post(baseURL+PathPrepareUpload, "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("prepare slow stream: err=%v resp=%+v", err, resp)
	}
	var pr PrepareUploadResponse
	_ = json.NewDecoder(resp.Body).Decode(&pr)
	resp.Body.Close()

	prReader, pw := io.Pipe()
	go func() {
		defer pw.Close()
		for i := 0; i < total; i++ {
			time.Sleep(40 * time.Millisecond)
			_, _ = pw.Write([]byte{'x'})
		}
	}()
	q := url.Values{"sessionId": {pr.SessionID}, "fileId": {"s"}, "token": {pr.Files["s"]}}
	req, _ := http.NewRequest(http.MethodPost, baseURL+PathUpload+"?"+q.Encode(), prReader)
	req.ContentLength = total
	r, err := hc.Do(req)
	if err != nil {
		t.Fatalf("slow steady server upload failed: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("slow steady server upload: want 200, got %d", r.StatusCode)
	}
	mu.Lock()
	got := string(stored["steady.bin"])
	mu.Unlock()
	if got != strings.Repeat("x", total) {
		t.Fatalf("unexpected steady stream bytes: %q", got)
	}

	// Client side: UploadTimeout = 150ms, slow steady body sent over ~400ms succeeds,
	// while a stalled body (> 150ms idle) fails with ErrNoAnswer.
	cli := NewClient(ClientConfig{AllowLoopback: true, UploadTimeout: 150 * time.Millisecond})
	slowSrvCert := testCert(t, "slow-cli-srv")
	slowSrv := NewServer(ServerConfig{
		AllowLoopback: true,
		IdleTimeout:   2 * time.Second,
		Hooks: Hooks{
			CanAnnounce:     func() bool { return true },
			RequestApproval: func(_ context.Context, _ IncomingRequest) (bool, error) { return true, nil },
			StoreFile: func(_ context.Context, _ IncomingRequest, f IncomingFile, lr *LimitedHashReader) (StoredFileResult, error) {
				_, _ = io.ReadAll(lr)
				return StoredFileResult{StoredName: f.Name}, nil
			},
		},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: slowSrv, TLSConfig: TLSConfig(slowSrvCert)}
	go func() { _ = hs.ServeTLS(ln, "", "") }()
	defer hs.Close()
	sdev := testDevice(netip.MustParseAddr("127.0.0.1"), ln.Addr().(*net.TCPAddr).Port, slowSrvCert, "SlowSrv")
	sbase := "https://" + sdev.Address

	makePrep := func(size int64) PrepareUploadResponse {
		t.Helper()
		b, _ := json.Marshal(PrepareUploadRequest{
			Info:  DeviceInfo{Alias: "CliSlow", Version: "2.1", Protocol: "https", Fingerprint: strings.Repeat("d", 64)},
			Files: map[string]FileMeta{"f": {ID: "f", FileName: "f.bin", Size: size, FileType: "application/octet-stream"}},
		})
		resp, err := hc.Post(sbase+PathPrepareUpload, "application/json", bytes.NewReader(b))
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("prepare: err=%v resp=%+v", err, resp)
		}
		var out PrepareUploadResponse
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		return out
	}

	var lastAct atomic.Int64
	lastAct.Store(time.Now().UnixNano())
	upHC, upTr, err := cli.pinnedHTTPClientWithActivity(sdev.Fingerprint, cli.uploadTimeout, &lastAct)
	if err != nil {
		t.Fatal(err)
	}
	defer upTr.CloseIdleConnections()

	// Slow steady writer: 10 bytes, 1 byte every 40ms (~400ms total > 150ms UploadTimeout).
	p1 := makePrep(total)
	r1, w1 := io.Pipe()
	go func() {
		defer w1.Close()
		for i := 0; i < total; i++ {
			time.Sleep(40 * time.Millisecond)
			_, _ = w1.Write([]byte{'z'})
		}
	}()
	if err := cli.uploadOneReader(context.Background(), upHC, sdev, p1.SessionID, preparedSendFile{id: "f", size: total, fileType: "application/octet-stream"}, p1.Files["f"], r1, nil); err != nil {
		t.Fatalf("client slow steady upload failed: %v", err)
	}

	// Stalled writer: pauses 300ms (> 150ms UploadTimeout) -> ErrNoAnswer.
	p2 := makePrep(total)
	r2, w2 := io.Pipe()
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = w2.Close()
	}()
	if err := cli.uploadOneReader(context.Background(), upHC, sdev, p2.SessionID, preparedSendFile{id: "f", size: total, fileType: "application/octet-stream"}, p2.Files["f"], r2, nil); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("client stalled upload: want ErrNoAnswer, got %v", err)
	}
}

func TestSessionCountNoDoubleDecrement(t *testing.T) {
	srvCert := testCert(t, "dbl-dec")
	enteredStore := make(chan struct{})
	releaseStore := make(chan struct{})
	ip, port, srv, _ := startTestServer(t, "127.0.0.1:0", srvCert, ServerConfig{
		AllowLoopback:    true,
		PrepareRateLimit: 50,
		Hooks: Hooks{
			CanAnnounce:     func() bool { return true },
			RequestApproval: func(_ context.Context, _ IncomingRequest) (bool, error) { return true, nil },
			StoreFile: func(_ context.Context, _ IncomingRequest, f IncomingFile, lr *LimitedHashReader) (StoredFileResult, error) {
				_, _ = io.ReadAll(lr)
				close(enteredStore)
				<-releaseStore
				return StoredFileResult{StoredName: f.Name}, nil
			},
		},
	})
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	baseURL := "https://" + FormatHostPort(ip, port)
	body, _ := json.Marshal(PrepareUploadRequest{
		Info:  DeviceInfo{Alias: "Race", Version: "2.1", Protocol: "https", Fingerprint: strings.Repeat("c", 64)},
		Files: map[string]FileMeta{"f1": {ID: "f1", FileName: "one.txt", Size: 2, FileType: "text/plain"}},
	})
	resp, err := hc.Post(baseURL+PathPrepareUpload, "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("prepare: err=%v resp=%+v", err, resp)
	}
	var pr PrepareUploadResponse
	_ = json.NewDecoder(resp.Body).Decode(&pr)
	resp.Body.Close()

	upDone := make(chan struct{})
	go func() {
		defer close(upDone)
		q := url.Values{"sessionId": {pr.SessionID}, "fileId": {"f1"}, "token": {pr.Files["f1"]}}
		r, err := hc.Post(baseURL+PathUpload+"?"+q.Encode(), "application/octet-stream", bytes.NewReader([]byte("ok")))
		if err == nil {
			r.Body.Close()
		}
	}()
	<-enteredStore
	srv.CancelAll()
	close(releaseStore)
	<-upDone

	srv.mu.Lock()
	count := srv.sessionCount
	srv.mu.Unlock()
	if count != 0 {
		t.Fatalf("expected sessionCount == 0 after CancelAll + upload finish, got %d", count)
	}
}

func TestPortTakenRetryAndPassiveScan(t *testing.T) {
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	takenPort := blocker.Addr().(*net.TCPAddr).Port

	peerCert := testCert(t, "other-ls")
	pip, _, _, _ := startTestServer(t, "127.0.0.1:0", peerCert, ServerConfig{
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "OtherLS", Fingerprint: CertFingerprint(peerCert.Certificate[0])}
			},
		},
	})

	myCert := testCert(t, "retry-me")
	var scanned atomic.Bool
	svc := NewService(ServiceConfig{
		Cert:              myCert,
		Port:              takenPort,
		AllowLoopback:     true,
		PortRetryInterval: 80 * time.Millisecond,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "RetryMe", Fingerprint: CertFingerprint(myCert.Certificate[0]), Port: takenPort, Protocol: "https"}
			},
		},
		ScanHosts: func(_ netip.Prefix, _ netip.Addr) []netip.Addr {
			scanned.Store(true)
			return []netip.Addr{pip}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc.Start(ctx)
	defer svc.Stop()
	nets := []Network{{Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/24")}}
	svc.Reconcile(ctx, true, nets, true)
	if !svc.PortTaken() {
		t.Fatal("expected PortTaken() == true while blocker holds port")
	}
	time.Sleep(50 * time.Millisecond)
	if !scanned.Load() {
		t.Fatal("expected passive /info scan to run while port is taken and window is open")
	}

	// Release blocker and wait past PortRetryInterval; Reconcile must reclaim the port.
	_ = blocker.Close()
	time.Sleep(110 * time.Millisecond)
	svc.Reconcile(ctx, true, nets, true)
	if svc.PortTaken() {
		t.Fatal("expected PortTaken() == false after port was released and retried")
	}
	dev, err := svc.Client().FetchInfo(ctx, netip.MustParseAddr("127.0.0.1"), takenPort, CertFingerprint(myCert.Certificate[0]))
	if err != nil || dev.Alias != "RetryMe" {
		t.Fatalf("expected reclaimed /info to answer, got dev=%+v err=%v", dev, err)
	}
}

func TestPerSourceAddrDeviceCap(t *testing.T) {
	store := newDeviceStore(time.Minute, MaxDiscoveredDevices)
	now := time.Now()
	// Add 4 real devices from distinct IPs.
	for i := 1; i <= 4; i++ {
		addr := netip.AddrFrom4([4]byte{192, 168, 1, byte(10 + i)})
		fp := strings.Repeat(itoa(i), 64)
		store.upsert(Device{ID: deviceIDFor(addr, 53317, fp), Alias: "Real", Address: FormatHostPort(addr, 53317), Addr: addr, Port: 53317, Protocol: "https", Fingerprint: fp}, now)
	}
	// Flood 50 entries from one IP changing port and fingerprint.
	flood := netip.MustParseAddr("192.168.1.99")
	for i := 0; i < 50; i++ {
		fp := shaHex([]byte("flood-" + itoa(i)))
		port := 40000 + i
		store.upsert(Device{ID: deviceIDFor(flood, port, fp), Alias: "Flood", Address: FormatHostPort(flood, port), Addr: flood, Port: port, Protocol: "https", Fingerprint: fp}, now.Add(time.Duration(i)*time.Millisecond))
	}
	list := store.list(now)
	realCount, floodCount := 0, 0
	for _, d := range list {
		if d.Addr == flood {
			floodCount++
		} else {
			realCount++
		}
	}
	if realCount != 4 {
		t.Fatalf("flood evicted real devices: realCount=%d total=%d", realCount, len(list))
	}
	if floodCount > MaxDevicesPerAddr {
		t.Fatalf("expected at most %d devices from flood IP, got %d", MaxDevicesPerAddr, floodCount)
	}
}

func TestJSONReadDeadlineAndConnLimit(t *testing.T) {
	srvCert := testCert(t, "limits")
	ip, port, _, _ := startTestServer(t, "127.0.0.1:0", srvCert, ServerConfig{
		AllowLoopback:   true,
		JSONReadTimeout: 120 * time.Millisecond,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
		},
	})
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte("{"))
		time.Sleep(350 * time.Millisecond)
		_ = pw.Close()
	}()
	req, _ := http.NewRequest(http.MethodPost, "https://"+FormatHostPort(ip, port)+PathPrepareUpload, pr)
	req.Header.Set("Content-Type", "application/json")
	r, err := hc.Do(req)
	if err == nil {
		r.Body.Close()
		if r.StatusCode != http.StatusRequestTimeout {
			t.Fatalf("stalled JSON body: want 408, got %d", r.StatusCode)
		}
	}

	// Connection cap closes excess open connections immediately.
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer rawLn.Close()
	lim := newConnLimitListener(rawLn, 2)
	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			c, err := lim.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()
	addr := rawLn.Addr().String()
	c1, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	c2, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	<-accepted
	<-accepted
	c3, err := net.Dial("tcp", addr)
	if err == nil {
		defer c3.Close()
		_ = c3.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		var buf [1]byte
		if n, rerr := c3.Read(buf[:]); n != 0 || rerr == nil {
			t.Fatalf("expected 3rd connection to be closed immediately, got n=%d err=%v", n, rerr)
		}
	}
}

func TestSlowAnswerOutlivesBodyDeadline(t *testing.T) {
	ip, port, _, _ := startTestServer(t, "127.0.0.1:0", testCert(t, "slow answer"), ServerConfig{
		AllowLoopback:   true,
		JSONReadTimeout: 100 * time.Millisecond,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			RequestApproval: func(ctx context.Context, _ IncomingRequest) (bool, error) {
				select {
				case <-time.After(500 * time.Millisecond):
					return true, nil
				case <-ctx.Done():
					return false, ctx.Err()
				}
			},
		},
	})
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	body := `{"info":{"alias":"A","version":"2.1"},"files":{"f":{"id":"f","fileName":"a.txt","size":1,"fileType":"text/plain"}}}`
	r, err := hc.Post("https://"+FormatHostPort(ip, port)+PathPrepareUpload, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("slow accept: want 200, got %d", r.StatusCode)
	}
}

func TestPortTakenKeepsSendingWorking(t *testing.T) {
	// Occupy a local TCP port to simulate the LocalSend desktop app.
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	takenPort := blocker.Addr().(*net.TCPAddr).Port

	myCert := testCert(t, "me")
	svc := NewService(ServiceConfig{
		Cert:          myCert,
		Port:          takenPort,
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "Me", Fingerprint: CertFingerprint(myCert.Certificate[0]), Port: takenPort, Protocol: "https"}
			},
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc.Start(ctx)
	defer svc.Stop()
	svc.Reconcile(ctx, true, []Network{{Addr: netip.MustParseAddr("127.0.0.1")}}, true)
	if !svc.PortTaken() {
		t.Fatal("expected PortTaken() == true when TCP port is already bound")
	}

	// Outbound send still works to another LocalSend peer!
	peerCert := testCert(t, "peer")
	var mu sync.Mutex
	stored := map[string][]byte{}
	pip, pport, _, _ := startTestServer(t, "127.0.0.1:0", peerCert, ServerConfig{
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce:     func() bool { return true },
			RequestApproval: func(_ context.Context, _ IncomingRequest) (bool, error) { return true, nil },
			StoreFile:       memStore(&stored, &mu),
		},
	})
	if err := svc.Send(ctx, testDevice(pip, pport, peerCert, "Peer"), SendRequest{Text: "still sends"}, nil); err != nil {
		t.Fatalf("send while port taken failed: %v", err)
	}
	mu.Lock()
	if string(stored["message.txt"]) != "still sends" {
		t.Fatalf("stored=%q", stored["message.txt"])
	}
	mu.Unlock()
}

func TestDiscoveryParsingAndPassiveLook(t *testing.T) {
	selfFP := strings.Repeat("a", 64)
	peerFP := strings.Repeat("b", 64)
	srcIP := netip.MustParseAddr("192.168.1.50")

	// Valid HTTPS announce.
	raw, _ := json.Marshal(Announcement{
		Alias:       "Phone",
		Version:     "2.1",
		DeviceModel: "iPhone",
		DeviceType:  "mobile",
		Fingerprint: strings.ToUpper(peerFP),
		Port:        53317,
		Protocol:    "https",
		Announce:    true,
	})
	dev, reply, ok := parseAnnouncement(raw, srcIP, selfFP, false)
	if !ok || !reply || dev.Alias != "Phone" || dev.DeviceType != "phone" || dev.OS != "ios" || dev.Fingerprint != peerFP {
		t.Fatalf("valid announce failed: dev=%+v reply=%v ok=%v", dev, reply, ok)
	}

	// Self announcement ignored.
	selfRaw, _ := json.Marshal(Announcement{Alias: "Me", Version: "2.1", Fingerprint: selfFP, Port: 53317, Protocol: "https"})
	if _, _, ok := parseAnnouncement(selfRaw, srcIP, selfFP, false); ok {
		t.Fatal("self announcement must be ignored")
	}

	// Plain HTTP announcement ignored.
	httpRaw, _ := json.Marshal(Announcement{Alias: "Plain", Version: "2.1", Fingerprint: peerFP, Port: 53317, Protocol: "http"})
	if _, _, ok := parseAnnouncement(httpRaw, srcIP, selfFP, false); ok {
		t.Fatal("plain HTTP announcement must be ignored")
	}

	// Unsupported v3 announcement ignored.
	v3Raw, _ := json.Marshal(Announcement{Alias: "Future", Version: "3.0", Fingerprint: peerFP, Port: 53317, Protocol: "https"})
	if _, _, ok := parseAnnouncement(v3Raw, srcIP, selfFP, false); ok {
		t.Fatal("unsupported version must be ignored")
	}

	// Passive Look() when not announcing discovers peer via GET /info.
	peerCert := testCert(t, "passive-peer")
	myCert := testCert(t, "passive-me")
	pip, pport, _, _ := startTestServer(t, "127.0.0.1:0", peerCert, ServerConfig{
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "PassivePeer", Fingerprint: CertFingerprint(peerCert.Certificate[0]), Port: 53317, Protocol: "https", DeviceType: "mobile", DeviceModel: "Pixel"}
			},
		},
	})
	svc := NewService(ServiceConfig{
		Cert:          myCert,
		Port:          pport,
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce: func() bool { return false },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "Me", Fingerprint: CertFingerprint(myCert.Certificate[0]), Port: pport, Protocol: "https"}
			},
		},
		ScanHosts: func(_ netip.Prefix, _ netip.Addr) []netip.Addr {
			return []netip.Addr{pip}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc.Start(ctx)
	defer svc.Stop()
	svc.Reconcile(ctx, false, []Network{{Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/24")}}, true)
	svc.Look(ctx)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(svc.Nearby()) == 1 && svc.Nearby()[0].Alias == "PassivePeer" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("passive Look did not discover peer: %+v", svc.Nearby())
}

func TestSendTakesManyPickedFiles(t *testing.T) {
	dir := t.TempDir()
	paths := make([]string, 300)
	for i := range paths {
		paths[i] = filepath.Join(dir, strconv.Itoa(i))
		if err := os.WriteFile(paths[i], []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, _, _, err := (&Client{}).collectSendFiles(SendRequest{Paths: paths})
	if err != nil || len(files) != len(paths) {
		t.Fatalf("%d files, %v", len(files), err)
	}
	if _, _, _, err := (&Client{}).collectSendFiles(SendRequest{Paths: make([]string, MaxFilesPerSession+1)}); err == nil {
		t.Fatal("no upper limit")
	}
}

func TestLookForgetsDevicesThatLeft(t *testing.T) {
	here := testCert(t, "here")
	ip, port, _, _ := startTestServer(t, "127.0.0.1:0", here, ServerConfig{
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{Alias: "Here", Fingerprint: CertFingerprint(here.Certificate[0]), Protocol: "https"}
			},
		},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gonePort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	svc := NewService(ServiceConfig{Cert: testCert(t, "me"), AllowLoopback: true})
	long := time.Now().Add(-time.Minute)
	svc.devices.upsert(testDevice(ip, port, here, "Here"), long)
	svc.devices.upsert(testDevice(ip, gonePort, testCert(t, "gone"), "Gone"), long)
	svc.RecordDevice(testDevice(ip, gonePort+1, testCert(t, "new"), "Just seen"))

	svc.Look(t.Context())
	svc.wg.Wait()
	var names []string
	for _, d := range svc.Nearby() {
		names = append(names, d.Alias)
	}
	if got := strings.Join(names, ","); got != "Here,Just seen" {
		t.Fatalf("nearby = %q", got)
	}
}

// MeDrop devices also speak LocalSend. They must not show up as LocalSend
// devices to each other, whichever way they are heard.
func TestMeDropIsNotALocalSendDevice(t *testing.T) {
	ip := netip.MustParseAddr("127.0.0.1")
	for _, medrop := range []bool{false, true} {
		cert := testCert(t, "other")
		other := DeviceInfo{Alias: "Other", Version: ProtocolVersion, Fingerprint: CertFingerprint(cert.Certificate[0]), Port: 53317, Protocol: "https", MeDrop: medrop}

		raw, err := encodeAnnouncement(other, 53317, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, ok := parseAnnouncement(raw, ip, "", true); ok == medrop {
			t.Errorf("announcement, medrop %v: listed %v", medrop, ok)
		}

		_, port, srv, _ := startTestServer(t, "127.0.0.1:0", cert, ServerConfig{
			AllowLoopback: true,
			Hooks:         Hooks{CanAnnounce: func() bool { return true }, SelfInfo: func() DeviceInfo { return other }},
		})
		registered := false
		srv.onRegister = func(Device) { registered = true }
		client := NewClient(ClientConfig{Cert: testCert(t, "me"), AllowLoopback: true, SelfInfo: func() DeviceInfo { return other }})
		if _, err := client.FetchInfo(context.Background(), ip, port, ""); (err != nil) != medrop {
			t.Errorf("asked, medrop %v: %v", medrop, err)
		}
		caller := other
		caller.Fingerprint = strings.Repeat("a", 64)
		if err := client.Register(context.Background(), Device{Protocol: "https", Addr: ip, Port: port, Address: FormatHostPort(ip, port), Fingerprint: other.Fingerprint}, caller); err != nil {
			t.Fatal(err)
		}
		if registered == medrop {
			t.Errorf("registered, medrop %v: listed %v", medrop, registered)
		}
	}
}
