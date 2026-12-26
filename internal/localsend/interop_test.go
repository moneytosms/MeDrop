package localsend

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestInteropRealLocalSendCLI exercises our Client against a real localsend-cli binary.
// Run with LOCALSEND_TEST_IP=<ip> LOCALSEND_TEST_PORT=<port> LOCALSEND_TEST_DEST=<dir>
// when localsend-cli is already listening under a PTY auto-accepter.
func TestInteropRealLocalSendCLI(t *testing.T) {
	ipStr := os.Getenv("LOCALSEND_TEST_IP")
	portStr := os.Getenv("LOCALSEND_TEST_PORT")
	destDir := os.Getenv("LOCALSEND_TEST_DEST")
	if ipStr == "" || portStr == "" || destDir == "" {
		t.Skip("set LOCALSEND_TEST_IP, LOCALSEND_TEST_PORT, and LOCALSEND_TEST_DEST to run real LocalSend CLI interop test")
	}
	targetIP, err := netip.ParseAddr(ipStr)
	if err != nil {
		t.Fatal(err)
	}
	var lsPort int
	if _, err := fmt.Sscanf(portStr, "%d", &lsPort); err != nil {
		t.Fatal(err)
	}

	srcDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcDir, "album", "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	sampleFile := filepath.Join(srcDir, "hello.txt")
	if err := os.WriteFile(sampleFile, []byte("hello from medrop test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "album", "top.txt"), []byte("top file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "album", "sub", "deep.txt"), []byte("deep file"), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	myCert := testCert(t, "MeDropInterop")
	client := NewClient(ClientConfig{
		Cert:          myCert,
		AllowLoopback: true,
		SelfInfo: func() DeviceInfo {
			return DeviceInfo{
				Alias:       "MeDropTest",
				Version:     ProtocolVersion,
				DeviceModel: "macOS",
				DeviceType:  "desktop",
				Fingerprint: CertFingerprint(myCert.Certificate[0]),
				Port:        DefaultPort,
				Protocol:    "https",
			}
		},
	})

	dev, err := client.FetchInfo(ctx, targetIP, lsPort, "")
	if err != nil {
		t.Fatalf("FetchInfo failed: %v", err)
	}
	t.Logf("FetchInfo OK: alias=%q model=%q type=%q fp=%s", dev.Alias, dev.DeviceModel, dev.DeviceType, dev.Fingerprint)

	// 1. Send single file.
	if err := client.Send(ctx, dev, SendRequest{Paths: []string{sampleFile}}, nil); err != nil {
		t.Fatalf("Send file failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(destDir, "hello.txt"))
	if err != nil || string(got) != "hello from medrop test" {
		t.Fatalf("received hello.txt mismatch: %q err=%v", got, err)
	}
	t.Log("Send file OK")

	// 2. Send nested folder (flattened LocalSend style).
	if err := client.Send(ctx, dev, SendRequest{Paths: []string{filepath.Join(srcDir, "album")}}, nil); err != nil {
		t.Fatalf("Send folder failed: %v", err)
	}
	readEither := func(relA, relB string) ([]byte, error) {
		if b, e := os.ReadFile(filepath.Join(destDir, relA)); e == nil {
			return b, nil
		}
		return os.ReadFile(filepath.Join(destDir, relB))
	}
	top, err1 := readEither("album/top.txt", "top.txt")
	deep, err2 := readEither("album/sub/deep.txt", "deep.txt")
	if err1 != nil || string(top) != "top file" || err2 != nil || string(deep) != "deep file" {
		var entries []string
		_ = filepath.WalkDir(destDir, func(p string, d os.DirEntry, e error) error {
			if e == nil && !d.IsDir() {
				rel, _ := filepath.Rel(destDir, p)
				entries = append(entries, rel)
			}
			return nil
		})
		t.Fatalf("folder contents mismatch (files=%v): top=%q/%v deep=%q/%v", entries, top, err1, deep, err2)
	}
	t.Log("Send folder OK")

	// 3. Send text message.
	if err := client.Send(ctx, dev, SendRequest{Text: "hi real localsend"}, nil); err != nil {
		t.Fatalf("Send text failed: %v", err)
	}
	t.Log("Send text OK")
}

// TestInteropRealLocalSendCLISendToUs runs localsend-cli send against our HTTPS Server.
// Skipped unless LOCALSEND_CLI_BIN and LOCALSEND_TEST_BIND are set (e.g. 10.42.0.186:53317).
func TestInteropRealLocalSendCLISendToUs(t *testing.T) {
	bin := os.Getenv("LOCALSEND_CLI_BIN")
	bindAddr := os.Getenv("LOCALSEND_TEST_BIND")
	if bin == "" || bindAddr == "" {
		t.Skip("set LOCALSEND_CLI_BIN and LOCALSEND_TEST_BIND to test receiving from localsend-cli")
	}
	host, _, err := net.SplitHostPort(bindAddr)
	if err != nil {
		t.Fatal(err)
	}
	myCert := testCert(t, "MeDropRecv")
	var mu sync.Mutex
	stored := map[string][]byte{}
	var seen []IncomingRequest
	srv := NewServer(ServerConfig{
		AllowLoopback: true,
		Hooks: Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() DeviceInfo {
				return DeviceInfo{
					Alias:       "MeDropRecv",
					Version:     ProtocolVersion,
					DeviceModel: "macOS",
					DeviceType:  "desktop",
					Fingerprint: CertFingerprint(myCert.Certificate[0]),
					Port:        DefaultPort,
					Protocol:    "https",
				}
			},
			RequestApproval: func(_ context.Context, req IncomingRequest) (bool, error) {
				mu.Lock()
				seen = append(seen, req)
				mu.Unlock()
				return true, nil
			},
			StoreFile: memStore(&stored, &mu),
		},
	})
	ln, err := net.Listen("tcp", bindAddr)
	if err != nil {
		t.Fatalf("listen %s: %v", bindAddr, err)
	}
	hs := &http.Server{Handler: srv, TLSConfig: TLSConfig(myCert)}
	go func() { _ = hs.ServeTLS(ln, "", "") }()
	defer hs.Close()

	scratch := t.TempDir()
	cfgDir := filepath.Join(scratch, "cfg")
	srcDir := filepath.Join(scratch, "src")
	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcDir, "dir", "inner"), 0700); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(srcDir, "real.txt")
	if err := os.WriteFile(fileA, []byte("from real localsend cli"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "dir", "a.txt"), []byte("a-data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "dir", "inner", "b.txt"), []byte("b-data"), 0600); err != nil {
		t.Fatal(err)
	}

	runSend := func(args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		full := append([]string{"--alias", "RealSender", "send", "--to", host}, args...)
		cmd := exec.CommandContext(ctx, bin, full...)
		cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+cfgDir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("localsend-cli %v failed: %v\n%s", args, err, out)
		}
		t.Logf("localsend-cli %v output:\n%s", args, out)
	}

	runSend(fileA)
	runSend(filepath.Join(srcDir, "dir"))
	runSend("--text", "hello from real cli text")

	mu.Lock()
	defer mu.Unlock()
	t.Logf("received requests: %d, stored keys: %v", len(seen), func() []string {
		var ks []string
		for k := range stored {
			ks = append(ks, k)
		}
		return ks
	}())
	for _, req := range seen {
		for _, f := range req.Files {
			t.Logf("  req kind=%s alias=%q fileName=%q raw=%q rel=%q size=%d type=%q hasPreview=%v sha=%q",
				req.Kind, req.SenderAlias, f.Name, f.RawName, f.Relative, f.Size, f.FileType, f.HasPreview, f.SHA256)
		}
	}
	if string(stored["real.txt"]) != "from real localsend cli" {
		t.Fatalf("missing or wrong real.txt: %q", stored["real.txt"])
	}
	if len(seen) < 3 {
		t.Fatalf("expected 3 incoming requests, got %d", len(seen))
	}
}
