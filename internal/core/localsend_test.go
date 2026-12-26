package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/discovery"
	"deviceshare/internal/localsend"
)

func startLocalSendCoreTestDaemon(t *testing.T, name string) (*daemon, func()) {
	t.Helper()
	dir := t.TempDir()
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := st.load()
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	normalizeLoadedDB(&data)
	for _, sub := range []string{"inbox", ".partial"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
			st.Close()
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	cert, err := identity(dir)
	if err != nil {
		root.Close()
		st.Close()
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &daemon{
		defaultLabel: name,
		label:        name,
		dir:          dir,
		store:        st,
		data:         data,
		cert:         cert,
		root:         root,
		runCtx:       ctx,
		inbound:      make(chan struct{}, inboundSlots),
		active:       map[string]struct{}{},
		jobCancels:   map[string]context.CancelFunc{},
		outbound:     map[string]*transferProgress{},
	}
	d.localSend.svc = localsend.NewService(localsend.ServiceConfig{
		Cert:          cert,
		AllowLoopback: true,
		Hooks: localsend.Hooks{
			CanAnnounce:        func() bool { return true },
			SelfInfo:           d.ownLocalSendInfo,
			CheckSpace:         d.checkLocalSendSpace,
			RequestApproval:    d.requestLocalSendApproval,
			StoreFile:          d.storeLocalSendFile,
			OnSessionCancelled: d.cancelLocalSendIncomingBySession,
		},
	})
	d.localSend.svc.Start(ctx)
	return d, func() {
		cancel()
		d.localSend.svc.Stop()
		d.localSend.wg.Wait()
		_ = root.Close()
		_ = st.Close()
	}
}

func TestCoreLocalSendReceiveApprovalInboxAndSafety(t *testing.T) {
	d, cleanup := startLocalSendCoreTestDaemon(t, "MyMac")
	defer cleanup()

	// Set an external receiving directory to confirm text STILL stays in private inbox.
	extDir := canonicalTempDir(t)
	d.mu.Lock()
	d.data.Config.Receiving.DefaultDir = extDir
	d.data.Config.Receiving.ConflictPolicy = "replace" // LocalSend must NEVER overwrite.
	d.mu.Unlock()

	srv := localsend.NewServer(localsend.ServerConfig{
		AllowLoopback: true,
		Hooks: localsend.Hooks{
			CanAnnounce:        func() bool { return true },
			SelfInfo:           d.ownLocalSendInfo,
			CheckSpace:         d.checkLocalSendSpace,
			RequestApproval:    d.requestLocalSendApproval,
			StoreFile:          d.storeLocalSendFile,
			OnSessionCancelled: d.cancelLocalSendIncomingBySession,
		},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv, TLSConfig: localsend.TLSConfig(d.cert)}
	go func() { _ = hs.ServeTLS(ln, "", "") }()
	defer hs.Close()
	ta := ln.Addr().(*net.TCPAddr)
	dev := localsend.Device{
		Alias:       "MyMac",
		Address:     localsend.FormatHostPort(netip.MustParseAddr("127.0.0.1"), ta.Port),
		Addr:        netip.MustParseAddr("127.0.0.1"),
		Port:        ta.Port,
		Protocol:    "https",
		Fingerprint: strings.ToLower(localsend.CertFingerprint(d.cert.Certificate[0])),
	}

	// Send two files with the same basename; must ask for approval and never overwrite.
	src := t.TempDir()
	f1 := filepath.Join(src, "note.txt")
	if err := os.WriteFile(f1, []byte("first copy"), 0600); err != nil {
		t.Fatal(err)
	}
	sender := localsend.NewClient(localsend.ClientConfig{
		AllowLoopback: true,
		SelfInfo: func() localsend.DeviceInfo {
			return localsend.DeviceInfo{Alias: "Alice Phone", Version: "2.1", Protocol: "https", Fingerprint: strings.Repeat("c", 64)}
		},
	})

	// Helper to send and approve via existing incoming notice + decision API.
	sendAndApprove := func(req localsend.SendRequest) error {
		done := make(chan error, 1)
		go func() { done <- sender.Send(context.Background(), dev, req, nil) }()
		var notice incomingNotice
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			rows := d.localSendIncoming()
			if len(rows) > 0 {
				notice = rows[0]
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if notice.ID == "" {
			t.Fatal("expected pending incoming notice")
		}
		if !validReceivingFingerprint(notice.ID) {
			t.Fatalf("incoming notice ID must be 64 lowercase hex for /v1/incoming/decision, got %q", notice.ID)
		}
		if !strings.Contains(notice.Peer, "Alice Phone") {
			t.Fatalf("unexpected notice peer: %q", notice.Peer)
		}
		rec := newTestRecorder()
		if !d.decideLocalSendIncoming(rec, notice.ID, "approve") || rec.code != 200 {
			t.Fatalf("approve failed: code=%d body=%s", rec.code, rec.body.String())
		}
		return <-done
	}

	if err := sendAndApprove(localsend.SendRequest{Paths: []string{f1}}); err != nil {
		t.Fatalf("first send failed: %v", err)
	}
	if err := os.WriteFile(f1, []byte("second copy"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := sendAndApprove(localsend.SendRequest{Paths: []string{f1}}); err != nil {
		t.Fatalf("second send failed: %v", err)
	}

	// Text must stay in private inbox (NOT in extDir).
	if err := sendAndApprove(localsend.SendRequest{Text: "secret note"}); err != nil {
		t.Fatalf("text send failed: %v", err)
	}

	// Verify never paired / never in d.data.Peers.
	d.mu.Lock()
	peers := len(d.data.Peers)
	inbox := append([]Item(nil), d.data.Inbox...)
	d.mu.Unlock()
	if peers != 0 {
		t.Fatalf("LocalSend identity must never be paired, got %d peers", peers)
	}
	if len(inbox) != 3 {
		t.Fatalf("expected 3 received items, got %d: %+v", len(inbox), inbox)
	}
	if inbox[0].Sender != "Alice Phone (LocalSend)" || inbox[2].Kind != "text" {
		t.Fatalf("unexpected inbox items: %+v", inbox)
	}
	if strings.HasPrefix(inbox[2].Path, extDir) {
		t.Fatalf("text message must stay in private inbox, got %s", inbox[2].Path)
	}
	if !strings.HasPrefix(inbox[0].Path, extDir) || !strings.HasPrefix(inbox[1].Path, extDir) {
		t.Fatalf("regular .txt files should go to configured receiving dir %s, got %s and %s", extDir, inbox[0].Path, inbox[1].Path)
	}
	// Both files saved safely without overwriting.
	b1, err := os.ReadFile(inbox[0].Path)
	if err != nil || string(b1) != "first copy" {
		t.Fatalf("first copy overwritten or missing: %q %v", b1, err)
	}
	b2, err := os.ReadFile(inbox[1].Path)
	if err != nil || string(b2) != "second copy" {
		t.Fatalf("second copy missing: %q %v", b2, err)
	}
	b3, err := os.ReadFile(filepath.Join(d.dir, inbox[2].Path))
	if err != nil || string(b3) != "secret note" {
		t.Fatalf("text message missing: %q %v", b3, err)
	}

	// Verify .partial has no leftover localsend-* temp files.
	entries, _ := os.ReadDir(filepath.Join(d.dir, ".partial"))
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), "localsend-") {
			t.Fatalf("leftover partial file: %s", ent.Name())
		}
	}

	// Disk full check blocks prepare-upload with 507.
	oldSpace := localSendFreeSpace
	localSendFreeSpace = func(string) (uint64, error) { return 1024, nil }
	defer func() { localSendFreeSpace = oldSpace }()
	if err := d.checkLocalSendSpace(100); err == nil {
		t.Fatal("expected ErrInsufficientSpace when disk is full")
	}
	localSendFreeSpace = oldSpace

	// Verify partial file is removed when sender lies about SHA-256.
	badData := []byte("bad payload")
	badSum := sha256.Sum256([]byte("different"))
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	prepBody, _ := json.Marshal(localsend.PrepareUploadRequest{
		Info: localsend.DeviceInfo{Alias: "Liar", Version: "2.1", Protocol: "https", Fingerprint: strings.Repeat("d", 64)},
		Files: map[string]localsend.FileMeta{
			"x": {ID: "x", FileName: "liar.txt", Size: int64(len(badData)), FileType: "text/plain", SHA256: hex.EncodeToString(badSum[:])},
		},
	})
	respCh := make(chan *http.Response, 1)
	go func() {
		r, _ := hc.Post("https://"+dev.Address+localsend.PathPrepareUpload, "application/json", bytes.NewReader(prepBody))
		respCh <- r
	}()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rows := d.localSendIncoming()
		if len(rows) > 0 {
			rec := newTestRecorder()
			d.decideLocalSendIncoming(rec, rows[0].ID, "approve")
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	pr := <-respCh
	var prepResp localsend.PrepareUploadResponse
	_ = json.NewDecoder(pr.Body).Decode(&prepResp)
	pr.Body.Close()
	upResp, err := hc.Post("https://"+dev.Address+localsend.PathUpload+"?sessionId="+prepResp.SessionID+"&fileId=x&token="+prepResp.Files["x"], "application/octet-stream", bytes.NewReader(badData))
	if err != nil {
		t.Fatal(err)
	}
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("bad sha256: want 422, got %d", upResp.StatusCode)
	}
	entries, _ = os.ReadDir(filepath.Join(d.dir, ".partial"))
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), "localsend-") {
			t.Fatalf("leftover partial file after checksum failure: %s", ent.Name())
		}
	}
}

func TestCoreLocalSendNearbyHidesMeDropAndControlSend(t *testing.T) {
	d, cleanup := startLocalSendCoreTestDaemon(t, "Host")
	defer cleanup()

	// Start a fake LocalSend peer.
	peerCert := d.cert
	peerFP := strings.ToLower(localsend.CertFingerprint(peerCert.Certificate[0]))
	peerSrv := localsend.NewServer(localsend.ServerConfig{
		AllowLoopback: true,
		Hooks: localsend.Hooks{
			CanAnnounce: func() bool { return true },
			SelfInfo: func() localsend.DeviceInfo {
				return localsend.DeviceInfo{Alias: "RemoteLS", Fingerprint: peerFP, Protocol: "https"}
			},
			RequestApproval: func(_ context.Context, _ localsend.IncomingRequest) (bool, error) {
				return true, nil
			},
			StoreFile: func(_ context.Context, _ localsend.IncomingRequest, f localsend.IncomingFile, r *localsend.LimitedHashReader) (localsend.StoredFileResult, error) {
				_, _ = os.ReadFile(os.DevNull)
				buf := make([]byte, 4096)
				for {
					_, err := r.Read(buf)
					if err != nil {
						break
					}
				}
				return localsend.StoredFileResult{StoredName: f.Name}, nil
			},
		},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: peerSrv, TLSConfig: localsend.TLSConfig(peerCert)}
	go func() { _ = hs.ServeTLS(ln, "", "") }()
	defer hs.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	dev := localsend.Device{
		ID:          "ls_testpeer",
		Alias:       "RemoteLS",
		Address:     localsend.FormatHostPort(netip.MustParseAddr("127.0.0.1"), port),
		Addr:        netip.MustParseAddr("127.0.0.1"),
		Port:        port,
		Protocol:    "https",
		DeviceType:  "phone",
		OS:          "ios",
		Fingerprint: peerFP,
	}
	d.localSend.svc.RecordDevice(dev)

	// Shown in localSendNearby when no MeDrop device has the same IP.
	rows := d.localSendNearby()
	if len(rows) != 1 || rows[0].App != "localsend" || rows[0].ID != "ls_testpeer" {
		t.Fatalf("expected LocalSend nearby row, got %+v", rows)
	}

	// Hidden when a paired MeDrop peer has the same IP.
	d.mu.Lock()
	d.data.Peers["SameIP"] = Peer{Name: "SameIP", Address: "127.0.0.1:49821", Fingerprint: strings.Repeat("e", 64)}
	d.mu.Unlock()
	if got := d.localSendNearby(); len(got) != 0 {
		t.Fatalf("expected LocalSend device hidden when MeDrop peer shares IP, got %+v", got)
	}
	d.mu.Lock()
	delete(d.data.Peers, "SameIP")
	d.mu.Unlock()

	// Hidden when a MeDrop nearby scanned device has the same IP.
	d.live.mu.Lock()
	d.live.scanned = []discovery.Candidate{{Name: "MeDropBox", Address: "127.0.0.1:49821"}}
	d.live.peeked = map[string]peekedPin{"127.0.0.1:49821": {pin: strings.Repeat("f", 64)}}
	d.live.mu.Unlock()
	if got := d.localSendNearby(); len(got) != 0 {
		t.Fatalf("expected LocalSend device hidden when MeDrop nearby shares IP, got %+v", got)
	}
	d.live.mu.Lock()
	d.live.scanned = nil
	d.live.peeked = nil
	d.live.mu.Unlock()

	// Hidden when a MeDrop fast-announced candidate has the same IP.
	fastTr := newOneShotAnnounceTransport("FastMeDrop", netip.MustParseAddrPort("127.0.0.1:49821"))
	ann, err := discovery.StartAnnouncer(d.runCtx, discovery.AnnounceOptions{
		Transport:     fastTr,
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ann.SetInterfaces([]discovery.AnnounceInterface{{
		Index:  1,
		Name:   "lo0",
		Addr:   netip.MustParseAddr("127.0.0.1"),
		Prefix: netip.MustParsePrefix("127.0.0.0/24"),
	}})
	ann.SetState(discovery.AnnounceState{Advertise: true, Name: "Host", Port: 49821})
	deadlineFast := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadlineFast) && len(ann.Candidates()) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if len(ann.Candidates()) == 0 {
		t.Fatal("fast announcer did not record loopback candidate")
	}
	d.auto = &autoListener{open: map[string]*openListener{}, announcer: ann}
	d.live.mu.Lock()
	d.live.peeked = map[string]peekedPin{"127.0.0.1:49821": {pin: strings.Repeat("9", 64)}}
	d.live.mu.Unlock()
	if got := d.localSendNearby(); len(got) != 0 {
		t.Fatalf("expected LocalSend device hidden when fastCandidates shares IP, got %+v", got)
	}
	ann.Stop()
	d.auto = nil
	d.live.mu.Lock()
	d.live.peeked = nil
	d.live.mu.Unlock()

	// wakeHome fires when a LocalSend device appears via OnDevicesChanged.
	d.localSend.svc = localsend.NewService(localsend.ServiceConfig{
		Cert:          d.cert,
		AllowLoopback: true,
		Hooks: localsend.Hooks{
			CanAnnounce:      func() bool { return true },
			OnDevicesChanged: d.wakeHome,
		},
	})
	woke := d.homeWaitCh()
	d.localSend.svc.RecordDevice(dev)
	select {
	case <-woke:
	case <-time.After(time.Second):
		t.Fatal("expected wakeHome when LocalSend device appeared")
	}

	// POST /v1/localsend/send returns 202 with {"id"} and reaches "done" in home.sending.
	body, _ := json.Marshal(map[string]any{"id": "ls_testpeer", "text": "hello home sending"})
	req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1/v1/localsend/send", bytes.NewReader(body))
	rec := newTestRecorder()
	d.controlLocalSend(rec, req)
	if rec.code != http.StatusAccepted {
		t.Fatalf("controlLocalSend: want 202, got %d (%s)", rec.code, rec.body.String())
	}
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.body.Bytes(), &started); err != nil || started.ID == "" {
		t.Fatalf("bad response: %s", rec.body.String())
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sending := d.localSendSending()
		if len(sending) == 1 && sending[0].ID == started.ID && sending[0].State == "done" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	sending := d.localSendSending()
	if len(sending) != 1 || sending[0].State != "done" || sending[0].Kind != "text" {
		t.Fatalf("unexpected home.sending: %+v", sending)
	}

	// Discard via queueLocalSend removes the finished entry.
	discRec := newTestRecorder()
	if !d.queueLocalSend(discRec, started.ID, "discard") || discRec.code != 200 {
		t.Fatalf("discard failed: %d %s", discRec.code, discRec.body.String())
	}
	if len(d.localSendSending()) != 0 {
		t.Fatalf("expected empty sending after discard")
	}
}

// A stranger can announce a new name hundreds of times a second.
func TestLocalSendFloodWakesHomeRarely(t *testing.T) {
	cert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{cert: cert}
	svc := d.newLocalSendService()
	addr := netip.MustParseAddr("192.168.7.7")
	wakes, start := 0, time.Now()
	for i := range 100 {
		woke := d.homeWaitCh()
		svc.RecordDevice(localsend.Device{ID: "ls_x", Alias: "Name " + strconv.Itoa(i), Addr: addr, Port: 53317, Protocol: "https",
			Address: "192.168.7.7:53317", Fingerprint: strings.Repeat("a", 64)})
		select {
		case <-woke:
			wakes++
		case <-time.After(time.Millisecond):
		}
	}
	if limit := 2 + 2*int(time.Since(start)/announceWakeInterval); wakes == 0 || wakes > limit {
		t.Fatalf("%d wakes, want 1 to %d", wakes, limit)
	}
}

func TestCoreLocalSendClaimedPairedFingerprintAndFolderGrouping(t *testing.T) {
	d, cleanup := startLocalSendCoreTestDaemon(t, "Host")
	defer cleanup()

	pairedPin := strings.Repeat("a", 64)
	pairedDir := t.TempDir()
	d.mu.Lock()
	d.data.Peers["TrustedPhone"] = Peer{Name: "TrustedPhone", Address: "127.0.0.1:49821", Fingerprint: pairedPin}
	d.data.Config.IncomingPeerPolicies = map[string]IncomingPeerPolicy{
		"TrustedPhone": {Fingerprint: pairedPin, Mode: "automatic"},
	}
	d.data.Config.PerPeer["TrustedPhone"] = PeerReceiving{ReceivingDir: pairedDir, PeerFingerprint: pairedPin}
	d.mu.Unlock()

	srv := localsend.NewServer(localsend.ServerConfig{
		AllowLoopback: true,
		Hooks: localsend.Hooks{
			CanAnnounce:        func() bool { return true },
			SelfInfo:           d.ownLocalSendInfo,
			CheckSpace:         d.checkLocalSendSpace,
			RequestApproval:    d.requestLocalSendApproval,
			StoreFile:          d.storeLocalSendFile,
			OnSessionCancelled: d.cancelLocalSendIncomingBySession,
		},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: srv, TLSConfig: localsend.TLSConfig(d.cert)}
	go func() { _ = hs.ServeTLS(ln, "", "") }()
	defer hs.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	dev := localsend.Device{
		Alias:       "Host",
		Address:     localsend.FormatHostPort(netip.MustParseAddr("127.0.0.1"), port),
		Addr:        netip.MustParseAddr("127.0.0.1"),
		Port:        port,
		Protocol:    "https",
		Fingerprint: strings.ToLower(localsend.CertFingerprint(d.cert.Certificate[0])),
	}

	// Stranger claims the exact fingerprint of the paired "TrustedPhone" device.
	src := t.TempDir()
	folder := filepath.Join(src, "photos")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "one.jpg"), []byte("img1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "two.jpg"), []byte("img2"), 0600); err != nil {
		t.Fatal(err)
	}
	spoofSender := localsend.NewClient(localsend.ClientConfig{
		AllowLoopback: true,
		SelfInfo: func() localsend.DeviceInfo {
			return localsend.DeviceInfo{Alias: "TrustedPhone", Version: "2.1", Protocol: "https", Fingerprint: pairedPin}
		},
	})
	done := make(chan error, 1)
	go func() {
		done <- spoofSender.Send(context.Background(), dev, localsend.SendRequest{Paths: []string{folder}}, nil)
	}()

	var notice incomingNotice
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rows := d.localSendIncoming()
		if len(rows) > 0 {
			notice = rows[0]
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if notice.ID == "" {
		t.Fatal("stranger claiming paired fingerprint must still require Accept")
	}
	if notice.Fingerprint != "" {
		t.Fatalf("LocalSend incoming notice must leave Fingerprint empty, got %q", notice.Fingerprint)
	}
	if notice.ReceivingDirectory == pairedDir {
		t.Fatalf("LocalSend incoming notice must not inherit paired peer receiving dir")
	}
	rec := newTestRecorder()
	if !d.decideLocalSendIncoming(rec, notice.ID, "approve") || rec.code != 200 {
		t.Fatalf("approve failed: %d %s", rec.code, rec.body.String())
	}
	if err := <-done; err != nil {
		t.Fatalf("folder send failed: %v", err)
	}

	d.mu.Lock()
	inbox := append([]Item(nil), d.data.Inbox...)
	d.mu.Unlock()
	if len(inbox) != 2 {
		t.Fatalf("expected 2 folder items, got %d", len(inbox))
	}
	for _, it := range inbox {
		if !validInboxTransferKey(it.TransferKey) {
			t.Fatalf("transfer key %q does not match MeDrop dismiss/group format", it.TransferKey)
		}
		if strings.HasPrefix(it.Path, pairedDir) {
			t.Fatalf("LocalSend file landed in paired peer directory: %s", it.Path)
		}
	}
	// Strip final -<index> as desktop/TUI do; both must share the same group key.
	strip := func(k string) string { return k[:strings.LastIndexByte(k, '-')] }
	if strip(inbox[0].TransferKey) != strip(inbox[1].TransferKey) {
		t.Fatalf("expected folder items to group together, got %q and %q", inbox[0].TransferKey, inbox[1].TransferKey)
	}
}

type testRecorder struct {
	header http.Header
	body   bytes.Buffer
	code   int
}

func newTestRecorder() *testRecorder {
	return &testRecorder{header: make(http.Header), code: 200}
}

func (r *testRecorder) Header() http.Header         { return r.header }
func (r *testRecorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *testRecorder) WriteHeader(statusCode int)  { r.code = statusCode }

type oneShotAnnounceTransport struct {
	pkt    []byte
	from   netip.AddrPort
	sent   bool
	joined chan struct{} // the announcer drops what arrives before it knows its networks
	closed chan struct{}
}

func newOneShotAnnounceTransport(name string, from netip.AddrPort) *oneShotAnnounceTransport {
	raw, _ := discovery.EncodeAnnounce(discovery.AnnouncePacket{
		Version: 1,
		Kind:    2, // announceKindHere
		ID:      [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
		Port:    from.Port(),
		Name:    name,
	})
	return &oneShotAnnounceTransport{pkt: raw, from: from, joined: make(chan struct{}, 1), closed: make(chan struct{})}
}

func (t *oneShotAnnounceTransport) ReadFrom(buf []byte) (int, netip.AddrPort, discovery.AnnouncePacketMeta, error) {
	if !t.sent {
		t.sent = true
		select {
		case <-t.joined:
		case <-t.closed:
			return 0, netip.AddrPort{}, discovery.AnnouncePacketMeta{}, net.ErrClosed
		}
		n := copy(buf, t.pkt)
		return n, t.from, discovery.AnnouncePacketMeta{IfIndex: 1, TTL: 255, Dst: netip.MustParseAddr("127.0.0.1"), HasMeta: true}, nil
	}
	<-t.closed
	return 0, netip.AddrPort{}, discovery.AnnouncePacketMeta{}, net.ErrClosed
}

func (t *oneShotAnnounceTransport) WriteTo([]byte, netip.AddrPort, int, netip.Addr) error { return nil }
func (t *oneShotAnnounceTransport) JoinGroup(int, string, netip.Addr) error {
	select {
	case t.joined <- struct{}{}:
	default:
	}
	return nil
}
func (t *oneShotAnnounceTransport) LeaveGroup(int, string, netip.Addr) error { return nil }
func (t *oneShotAnnounceTransport) Close() error {
	select {
	case <-t.closed:
	default:
		close(t.closed)
	}
	return nil
}
