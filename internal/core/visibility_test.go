package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/discovery"
)

func TestVisibilityPersistenceAndListeningCompatibility(t *testing.T) {
	old := localNetworks
	localNetworks = func() ([]localNetwork, error) {
		return []localNetwork{{Kind: "mesh", Interface: "test0", Address: "127.0.0.1"}}, nil
	}
	t.Cleanup(func() { localNetworks = old })

	dir := canonicalTempDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, dir, ListenAuto, "Desk") }()
	waitStart := func() *testDaemon {
		d := &testDaemon{dir: dir}
		waitFor(t, "daemon start", func() bool {
			a, ae := os.ReadFile(filepath.Join(dir, "control.addr"))
			tok, te := os.ReadFile(filepath.Join(dir, "control.token"))
			d.addr, d.token = string(a), string(tok)
			return ae == nil && te == nil
		})
		d.status = getStatus(t, d)
		return d
	}
	stop := func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("daemon exit: %v", err)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("daemon stop timeout")
		}
	}

	a := waitStart()
	if got := controlJSON[homeView](t, a, "/v1/home").Visible; got != "off" {
		t.Fatalf("default visibility = %q, want off", got)
	}
	if got := controlJSON[listeningView](t, a, "/v1/listening"); got.Asked || got.On {
		t.Fatalf("new install listening = %+v", got)
	}

	// Reject invalid mode.
	if code, _ := callControl(a, "POST", "/v1/visibility", []byte(`{"mode":"bogus"}`)); code != 400 {
		t.Fatalf("invalid visibility status = %d", code)
	}

	// Switch to mine, verify persisted across restart.
	post(t, a, "/v1/visibility", map[string]string{"mode": "mine"}, 200)
	if got := controlJSON[homeView](t, a, "/v1/home"); got.Visible != "mine" || !got.Listening.On || !got.Listening.Reachable {
		t.Fatalf("mine home = %+v", got.Listening)
	}
	// Legacy /v1/listening {"on": true} must preserve "mine".
	post(t, a, "/v1/listening", map[string]bool{"on": true}, 200)
	if got := controlJSON[homeView](t, a, "/v1/home").Visible; got != "mine" {
		t.Fatalf("POST /v1/listening on=true overwrote mine with %q", got)
	}

	stop()
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	done = make(chan error, 1)
	go func() { done <- Run(ctx, dir, ListenAuto, "Desk") }()
	a = waitStart()
	defer stop()

	if got := controlJSON[homeView](t, a, "/v1/home").Visible; got != "mine" {
		t.Fatalf("visibility after restart = %q, want mine", got)
	}
	// Stranger cannot call about or start pairing in mine mode.
	stranger := startAlone(t, "Stranger", "127.0.0.1:0")
	scert, err := identity(stranger.dir)
	if err != nil {
		t.Fatal(err)
	}
	addr := controlJSON[homeView](t, a, "/v1/home").Self.Address
	callPeer := func(path, body string) int {
		tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{scert}, InsecureSkipVerify: true}}
		defer tr.CloseIdleConnections()
		req, _ := http.NewRequest(http.MethodPost, peerURL(addr, pairPathPrefix+path), strings.NewReader(body))
		res, err := (&http.Client{Transport: tr, Timeout: 2 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := callPeer("about", ""); code != http.StatusForbidden {
		t.Fatalf("about in mine mode = %d, want 403", code)
	}
	commit := pairCommit(newNonce())
	startBody := `{"name":"Stranger","commit":"` + hex.EncodeToString(commit[:]) + `"}`
	if code := callPeer("start", startBody); code != http.StatusForbidden {
		t.Fatalf("stranger start in mine mode = %d, want 403", code)
	}

	// A card drawn ahead for a tap is shown to nobody yet.
	post(t, a, "/v1/pair/nearby/card", map[string]bool{"prepare": true}, 200)
	if code := callPeer("start", startBody); code != http.StatusForbidden {
		t.Fatalf("stranger start after a prepared card = %d, want 403", code)
	}

	// Opening QR card in mine mode allows scanning stranger to start pairing.
	cardRaw := post(t, a, "/v1/pair/nearby/card", map[string]string{}, 200)
	var cardResp struct {
		Card string `json:"card"`
	}
	if err := json.Unmarshal(cardRaw, &cardResp); err != nil || cardResp.Card == "" {
		t.Fatalf("bad card response: %s", cardRaw)
	}
	if code := callPeer("start", startBody); code != http.StatusOK {
		t.Fatalf("QR-allowed start in mine mode = %d, want 200", code)
	}

	// Legacy /v1/listening {"on": false} turns visibility off.
	post(t, a, "/v1/listening", map[string]bool{"on": false}, 200)
	if got := controlJSON[homeView](t, a, "/v1/home").Visible; got != "off" {
		t.Fatalf("visibility after listening off = %q, want off", got)
	}

	// Legacy /v1/listening {"on": true} from off becomes everyone.
	post(t, a, "/v1/listening", map[string]bool{"on": true}, 200)
	if got := controlJSON[homeView](t, a, "/v1/home").Visible; got != "everyone" {
		t.Fatalf("visibility after listening on from off = %q, want everyone", got)
	}
}

func TestVisibilityMigrationFromLegacyListeningOn(t *testing.T) {
	if got := normalizeVisibility(DaemonConfig{Listening: ListeningSettings{Asked: true, On: true}}); got != "everyone" {
		t.Fatalf("legacy on migrated to %q, want everyone", got)
	}
	if got := normalizeVisibility(DaemonConfig{Listening: ListeningSettings{Asked: false, On: false}}); got != "off" {
		t.Fatalf("new install migrated to %q, want off", got)
	}
	if got := normalizeVisibility(DaemonConfig{Visibility: "mine", Listening: ListeningSettings{Asked: true, On: true}}); got != "mine" {
		t.Fatalf("explicit mine overwritten by %q", got)
	}
}

func TestVisibilityChangedWhileRequestOpen(t *testing.T) {
	old := localNetworks
	localNetworks = func() ([]localNetwork, error) {
		return []localNetwork{{Kind: "mesh", Interface: "test0", Address: "127.0.0.1"}}, nil
	}
	t.Cleanup(func() { localNetworks = old })
	d := &daemon{
		label:  "Desk",
		runCtx: context.Background(),
		cert:   tls.Certificate{Certificate: [][]byte{[]byte("local identity")}},
		auto: &autoListener{
			open:  map[string]*openListener{"127.0.0.1": {network: localNetwork{Kind: "mesh", Interface: "test0", Address: "127.0.0.1"}, address: "127.0.0.1:49821", server: &http.Server{}}},
			serve: func() *http.Server { return &http.Server{} },
		},
		data: db{Config: DaemonConfig{Visibility: visibilityEveryone, Listening: ListeningSettings{Asked: true, On: true}}},
	}
	nonce := newNonce()
	commit := pairCommit(nonce)
	wire, _ := json.Marshal(pairHello{Name: "Stranger", Commit: hex.EncodeToString(commit[:])})
	r := httptest.NewRequest(http.MethodPost, "https://local"+pairPathPrefix+"start", bytes.NewReader(wire))
	r.RemoteAddr = "192.168.1.9:49821"
	w := httptest.NewRecorder()
	d.receivePairing(w, r, "stranger-pin")
	if w.Code != http.StatusOK {
		t.Fatalf("start status = %d: %s", w.Code, w.Body)
	}
	var hello pairHello
	_ = json.Unmarshal(w.Body.Bytes(), &hello)

	// Switch visibility to mine while the unshown stranger request is open.
	d.mu.Lock()
	d.data.Config.Visibility = visibilityMine
	d.mu.Unlock()
	d.applyVisibility(visibilityMine)

	rev, _ := json.Marshal(pairReveal{ID: hello.ID, Nonce: hex.EncodeToString(nonce[:])})
	r2 := httptest.NewRequest(http.MethodPost, "https://local"+pairPathPrefix+"reveal", bytes.NewReader(rev))
	w2 := httptest.NewRecorder()
	d.receivePairing(w2, r2, "stranger-pin")
	if w2.Code != http.StatusNotFound {
		t.Fatalf("reveal succeeded after visibility switched to mine: %d", w2.Code)
	}
}

func TestHomeLongPollWakesImmediately(t *testing.T) {
	a, _ := startDaemonPair(t)
	v := controlJSON[homeView](t, a, "/v1/home")
	waitFor(t, "presence ready", func() bool {
		v = controlJSON[homeView](t, a, "/v1/home")
		return v.People[0].Presence == "ready"
	})
	// Other changes, such as this computer's real tailnet, may answer first, so
	// keep asking as an app does.
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		for next := v; len(next.Sending) == 0 && t.Context().Err() == nil; {
			next = controlJSON[homeView](t, a, "/v1/home?since="+next.Revision)
		}
	}()
	time.Sleep(40 * time.Millisecond)
	post(t, a, "/v1/visibility", map[string]string{"mode": "everyone"}, 409) // fixed mode, no change
	start := time.Now()
	post(t, a, "/v1/send", map[string]any{"peer": "B", "kind": "text", "text": "ping"}, 202)
	select {
	case <-answered:
		t.Logf("home long-poll woke on send in %v", time.Since(start))
	case <-time.After(2 * time.Second):
		t.Fatal("home long-poll did not wake")
	}

	// Verify discovery/presence change wakes home long-poll immediately (not next 400ms tick).
	d := &daemon{
		label:  "Alpha",
		runCtx: context.Background(),
		data:   db{Config: DaemonConfig{Visibility: visibilityEveryone, Listening: ListeningSettings{Asked: true, On: true}}},
	}
	wch := d.homeWaitCh()
	dStart := time.Now()
	d.setPresence("pin-1", presence{ready: true, known: true, route: "127.0.0.1:49821"})
	select {
	case <-wch:
		dElapsed := time.Since(dStart)
		t.Logf("homeWaitCh woke on presence change in %v", dElapsed)
		if dElapsed > 50*time.Millisecond {
			t.Fatalf("homeWaitCh took too long: %v", dElapsed)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("homeWaitCh did not wake on presence change")
	}
}

type loopbackHub struct {
	mu    sync.Mutex
	nodes map[netip.AddrPort]*hubTransport
}

func newLoopbackHub() *loopbackHub {
	return &loopbackHub{nodes: map[netip.AddrPort]*hubTransport{}}
}

func (h *loopbackHub) add(addr netip.AddrPort) *hubTransport {
	t := &hubTransport{
		hub:  h,
		addr: addr,
		in:   make(chan hubMsg, 128),
	}
	h.mu.Lock()
	h.nodes[addr] = t
	h.mu.Unlock()
	return t
}

func (h *loopbackHub) send(from netip.AddrPort, to netip.AddrPort, data []byte) {
	cp := make([]byte, len(data))
	copy(cp, data)
	h.mu.Lock()
	defer h.mu.Unlock()
	isGroup := to.Addr().IsMulticast() || to.Addr() == netip.MustParseAddr("127.255.255.255")
	for addr, node := range h.nodes {
		if isGroup || addr == to {
			select {
			case node.in <- hubMsg{data: cp, from: from, meta: discovery.AnnouncePacketMeta{HasMeta: true, IfIndex: 1, TTL: 255, Dst: to.Addr()}}:
			default:
			}
		}
	}
}

type hubMsg struct {
	data []byte
	from netip.AddrPort
	meta discovery.AnnouncePacketMeta
}

type hubTransport struct {
	hub    *loopbackHub
	addr   netip.AddrPort
	in     chan hubMsg
	mu     sync.Mutex
	closed bool
}

func (t *hubTransport) ReadFrom(buf []byte) (int, netip.AddrPort, discovery.AnnouncePacketMeta, error) {
	msg, ok := <-t.in
	if !ok {
		return 0, netip.AddrPort{}, discovery.AnnouncePacketMeta{}, context.Canceled
	}
	return copy(buf, msg.data), msg.from, msg.meta, nil
}

func (t *hubTransport) WriteTo(p []byte, to netip.AddrPort, _ int, _ netip.Addr) error {
	t.hub.send(t.addr, to, p)
	return nil
}

func (t *hubTransport) JoinGroup(int, string, netip.Addr) error  { return nil }
func (t *hubTransport) LeaveGroup(int, string, netip.Addr) error { return nil }
func (t *hubTransport) Close() error {
	t.hub.mu.Lock()
	delete(t.hub.nodes, t.addr)
	t.hub.mu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		t.closed = true
		close(t.in)
	}
	return nil
}

func TestEndToEndAnnounceToHomeAndSpoofRejected(t *testing.T) {
	old := localNetworks
	localNetworks = func() ([]localNetwork, error) {
		return []localNetwork{{Kind: "mesh", Interface: "test0", Address: "127.0.0.1"}}, nil
	}
	t.Cleanup(func() { localNetworks = old })

	// Engine B listens on loopback auto port (never touches 49821/49822).
	b := startAlone(t, "Beta", ListenAuto)
	post(t, b, "/v1/visibility", map[string]string{"mode": "everyone"}, 200)
	bAddr := controlJSON[homeView](t, b, "/v1/home").Self.Address
	bAP := netip.MustParseAddrPort(bAddr)

	hub := newLoopbackHub()
	trA := hub.add(netip.MustParseAddrPort("127.0.0.1:51001"))
	trB := hub.add(netip.MustParseAddrPort("127.0.0.1:51002"))

	aCert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &daemon{
		label:        "Alpha",
		dir:          t.TempDir(),
		fixedAddress: "127.0.0.1:0",
		auto:         &autoListener{open: map[string]*openListener{}},
		runCtx:       ctx,
		cert:         aCert,
		data:         db{Config: DaemonConfig{Visibility: visibilityEveryone, Listening: ListeningSettings{Asked: true, On: true}}},
	}
	annA, err := discovery.StartAnnouncer(ctx, discovery.AnnounceOptions{
		Port:          51000,
		Transport:     trA,
		AllowLoopback: true,
		OnEvent:       a.onAnnounceEvent,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer annA.Stop()
	a.auto.announcer = annA

	annB, err := discovery.StartAnnouncer(ctx, discovery.AnnounceOptions{
		Port:          51000,
		Transport:     trB,
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	lo := []discovery.AnnounceInterface{{
		Name:   "lo0",
		Index:  1,
		Addr:   netip.MustParseAddr("127.0.0.1"),
		Prefix: netip.MustParsePrefix("127.0.0.0/8"),
	}}
	annA.SetInterfaces(lo)
	a.noteHomeWindowOpen()
	annA.NoteWindowOpen()

	firstWait := a.homeWaitCh()
	start := time.Now()
	annB.SetInterfaces(lo)
	// Deliberately put a spoofed label in the UDP packet to prove peek+about win.
	annB.SetState(discovery.AnnounceState{Advertise: true, Name: "Spoofed", Device: "computer", Port: bAP.Port()})

	select {
	case <-firstWait:
	case <-time.After(time.Second):
		t.Fatal("home wait channel did not wake immediately on announce")
	}

	var nearby []homeNearby
	waitFor(t, "Beta visible via real announcer + peek + about", func() bool {
		nearby = a.homeView("Alpha").Nearby
		return len(nearby) == 1
	})
	elapsed := time.Since(start)
	if nearby[0].Name != "Beta" || nearby[0].Address != bAddr {
		t.Fatalf("trusted spoofed hint instead of about: %+v", nearby)
	}
	t.Logf("two-engine announce -> peek -> about -> visible took %v", elapsed)
	if elapsed > 2*time.Second {
		t.Fatalf("took too long to appear: %v", elapsed)
	}

	// Stopping Beta sends bye and removes Beta from Nearby immediately.
	goneStart := time.Now()
	annB.Stop()
	waitFor(t, "Beta removed on bye", func() bool {
		return len(a.homeView("Alpha").Nearby) == 0
	})
	t.Logf("two-engine bye -> removed took %v", time.Since(goneStart))

	// A spoofed announcement pointing at a closed port must NEVER appear.
	spoofTr := hub.add(netip.MustParseAddrPort("127.0.0.1:51003"))
	spoofPkt, _ := discovery.EncodeAnnounce(discovery.AnnouncePacket{
		Kind:   1,
		Port:   1,
		Device: "computer",
		ID:     [16]byte{0xde, 0xad},
		Name:   "Ghost",
	})
	_ = spoofTr.WriteTo(spoofPkt, netip.AddrPortFrom(netip.MustParseAddr(discovery.AnnounceGroup), 51000), 1, netip.MustParseAddr("127.0.0.1"))
	time.Sleep(150 * time.Millisecond)
	for _, n := range a.homeView("Alpha").Nearby {
		if n.Name == "Ghost" {
			t.Fatal("unverified spoofed announce appeared in Nearby")
		}
	}

	// Paired device becomes Ready immediately on announce (no 10s wait).
	pA, pB := startDaemonPair(t)
	_ = pA
	pBAddr := pB.status.Address
	pBAP := netip.MustParseAddrPort(pBAddr)
	pACert, err := identity(pA.dir)
	if err != nil {
		t.Fatal(err)
	}
	pairedA := &daemon{
		dir:          t.TempDir(),
		label:        "PairedA",
		fixedAddress: "127.0.0.1:0",
		auto:         &autoListener{open: map[string]*openListener{}},
		runCtx:       ctx,
		cert:         pACert,
		data: db{
			Config: DaemonConfig{Visibility: visibilityEveryone, Listening: ListeningSettings{Asked: true, On: true}},
			Peers:  map[string]Peer{"B": {Name: "B", Fingerprint: pB.status.Fingerprint, Address: pBAddr}},
		},
	}
	annPA, err := discovery.StartAnnouncer(ctx, discovery.AnnounceOptions{
		Port:          51000,
		Transport:     hub.add(netip.MustParseAddrPort("127.0.0.1:51005")),
		AllowLoopback: true,
		OnEvent:       pairedA.onAnnounceEvent,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer annPA.Stop()
	pairedA.auto.announcer = annPA
	annPA.SetInterfaces(lo)
	annPB, err := discovery.StartAnnouncer(ctx, discovery.AnnounceOptions{
		Port:          51000,
		Transport:     hub.add(netip.MustParseAddrPort("127.0.0.1:51006")),
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer annPB.Stop()
	readyStart := time.Now()
	annPB.SetInterfaces(lo)
	annPB.SetState(discovery.AnnounceState{Advertise: true, Name: "B", Device: "computer", Port: pBAP.Port()})
	waitFor(t, "paired B ready immediately on announce", func() bool {
		people := pairedA.homeView("PairedA").People
		return len(people) == 1 && people[0].Presence == "ready"
	})
	t.Logf("paired announce -> ready took %v", time.Since(readyStart))

	cancel()
	a.background.Wait()
	pairedA.background.Wait()
	for _, d := range []*daemon{a, pairedA} { // Windows cannot remove an open database
		if d.store != nil {
			_ = d.store.Close()
		}
	}
}

func TestAnnounceFloodLimitsDialsCandidatesWakeupsAndAllowsHonestDevice(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{
		label:        "Alpha",
		fixedAddress: "127.0.0.1:0",
		auto:         &autoListener{open: map[string]*openListener{}},
		runCtx:       ctx,
		cert:         cert,
		data:         db{Config: DaemonConfig{Visibility: visibilityEveryone, Listening: ListeningSettings{Asked: true, On: true}}},
	}

	// Slow dummy TCP listener to count announcement peek dials.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var dials syncatomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			go func(conn net.Conn) {
				defer conn.Close()
				time.Sleep(150 * time.Millisecond)
			}(c)
		}
	}()
	slowPort := ln.Addr().(*net.TCPAddr).Port

	// 1. No window open -> unpaired announce events must NOT dial at all.
	for i := range 5 {
		d.onAnnounceEvent(discovery.AnnounceEvent{
			Kind:      discovery.AnnounceAdded,
			Candidate: discovery.Candidate{Name: "ClosedWin", Address: fmt.Sprintf("127.0.0.1:%d", slowPort+i)},
		})
	}
	time.Sleep(60 * time.Millisecond)
	d.background.Wait()
	if got := dials.Load(); got != 0 {
		t.Fatalf("peeked %d times while no home window was open", got)
	}

	// 2. Open window -> flood 40 distinct candidate addresses and count wakeups + concurrent peeks.
	d.noteHomeWindowOpen()
	var wakeups syncatomic.Int32
	stopWatch := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		for {
			ch := d.homeWaitCh()
			select {
			case <-ch:
				wakeups.Add(1)
			case <-stopWatch:
				return
			}
		}
	}()
	// Ensure watcher registered before burst starts.
	time.Sleep(10 * time.Millisecond)
	for i := range 40 {
		d.onAnnounceEvent(discovery.AnnounceEvent{
			Kind:      discovery.AnnounceAdded,
			Candidate: discovery.Candidate{Name: "Flood", Address: ln.Addr().String()},
		})
		// Distinct fake ports ensure peekAddressNow hits the homeProbes cap rather than address dedupe.
		d.peekAddressNow(fmt.Sprintf("127.0.0.1:%d", slowPort+i), true)
	}
	// First wakeup fires immediately; the rest within 50ms are coalesced.
	time.Sleep(20 * time.Millisecond)
	if got := wakeups.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced wakeup within 20ms, got %d", got)
	}
	d.live.mu.Lock()
	activePeeks := len(d.live.peeking)
	d.live.mu.Unlock()
	if activePeeks > homeProbes {
		t.Fatalf("active peeks %d exceeded homeProbes %d", activePeeks, homeProbes)
	}
	close(stopWatch)
	<-watchDone
	// Drain background peeks cleanly.
	cancel()
	d.background.Wait()
}

func TestMobileNetworkIndexPassedToLanAnnounce(t *testing.T) {
	t.Cleanup(func() { SetMobileNetworks(nil) })
	SetMobileNetworks([]MobileNetwork{
		{Kind: "lan", Interface: "fakewlan0", Address: "192.168.43.1", Prefix: 24, Index: 17},
		{Kind: "lan", Interface: "fakewlan1", Address: "192.168.44.1", Prefix: 24, Index: 0},
	})
	nets, err := localNetworks()
	if err != nil {
		t.Fatal(err)
	}
	ifaces := lanAnnounceInterfaces(nets)
	if len(ifaces) != 2 || ifaces[0].Index != 17 || ifaces[1].Index != 0 {
		t.Fatalf("unexpected lanAnnounceInterfaces: %+v", ifaces)
	}
}

func TestEnsureAnnouncerRetryBackoff(t *testing.T) {
	a := &autoListener{
		open:             map[string]*openListener{},
		announcerRetryAt: time.Now().Add(announcerRetryInterval),
	}
	d := &daemon{}
	if got := a.ensureAnnouncer(context.Background(), d); got != nil {
		t.Fatalf("expected retry backoff to skip start, got %v", got)
	}
}

// Off opens no port to other devices, except while this device looks for them.
func TestOffClosesTheAnnounceSocket(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := newLoopbackHub()
	at := netip.MustParseAddrPort("127.0.0.1:49822")
	ann, err := discovery.StartAnnouncer(ctx, discovery.AnnounceOptions{Transport: hub.add(at), AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	defer ann.Stop()
	open := func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return hub.nodes[at] != nil
	}
	a := &autoListener{open: map[string]*openListener{}, announcer: ann, wakeCh: make(chan struct{}, 1)}
	d := &daemon{auto: a, runCtx: ctx, data: db{Config: DaemonConfig{Visibility: visibilityOff}}}
	d.noteHomeWindowOpen()
	a.follow(ctx, d)
	if !open() {
		t.Fatal("closed while a home screen looks for devices")
	}
	d.live.windowUntil = time.Time{}
	a.follow(ctx, d)
	if open() {
		t.Fatal("still open to the network in Off")
	}
	a.noteWindowOpen()
	select {
	case <-a.wakeCh:
	default:
		t.Fatal("a home screen that opens must bring it back at once")
	}
}

func TestTailnetConnectionFloodAndLoopLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{
		label:        "Alpha",
		fixedAddress: "127.0.0.1:0",
		auto:         &autoListener{open: map[string]*openListener{}},
		runCtx:       ctx,
		cert:         cert,
		data:         db{Config: DaemonConfig{Visibility: visibilityEveryone, Listening: ListeningSettings{Asked: true, On: true}}},
	}
	peerIP := netip.MustParseAddr("100.64.10.20")

	// Window closed: must ignore inbound tailnet connection completely.
	d.noteTailnetConnection(peerIP)
	d.live.mu.Lock()
	closedSeen := len(d.live.tailnetSeenAt)
	d.live.mu.Unlock()
	if closedSeen != 0 {
		t.Fatalf("recorded tailnet connection while window closed: %d", closedSeen)
	}

	// Open window and flood 100 inbound connects from the same tailnet IP.
	d.noteHomeWindowOpen()
	for range 100 {
		d.noteTailnetConnection(peerIP)
	}
	d.live.mu.Lock()
	seenCount := len(d.live.tailnetSeenAt)
	heardCount := len(d.live.tailnetHeard)
	d.live.mu.Unlock()
	if seenCount != 1 || heardCount > 1 {
		t.Fatalf("unexpected tailnet maps after flood: seen=%d heard=%d", seenCount, heardCount)
	}

	// Non-tailnet IP must be ignored.
	d.noteTailnetConnection(netip.MustParseAddr("192.168.1.50"))
	d.live.mu.Lock()
	afterLAN := len(d.live.tailnetSeenAt)
	d.live.mu.Unlock()
	if afterLAN != 1 {
		t.Fatalf("non-tailnet IP entered tailnetSeenAt: %d", afterLAN)
	}

	// Two devices checking each other: cooldown prevents looping faster than 4s.
	a, b := startDaemonPair(t)
	_ = b
	aCert, _ := identity(a.dir)
	dA := &daemon{
		label:        "A",
		fixedAddress: "127.0.0.1:0",
		auto:         &autoListener{open: map[string]*openListener{}},
		runCtx:       ctx,
		cert:         aCert,
		data:         db{Config: DaemonConfig{Visibility: visibilityEveryone, Listening: ListeningSettings{Asked: true, On: true}}},
	}
	dA.noteHomeWindowOpen()
	dA.noteTailnetConnection(peerIP)
	dA.live.mu.Lock()
	firstAt := dA.live.tailnetSeenAt[netip.AddrPortFrom(peerIP, discovery.DefaultTailscalePeerPort).String()]
	dA.live.mu.Unlock()
	dA.noteTailnetConnection(peerIP)
	dA.live.mu.Lock()
	secondAt := dA.live.tailnetSeenAt[netip.AddrPortFrom(peerIP, discovery.DefaultTailscalePeerPort).String()]
	dA.live.mu.Unlock()
	if !secondAt.Equal(firstAt) {
		t.Fatalf("cooldown failed to suppress repeat check within 4s: %v vs %v", firstAt, secondAt)
	}
	cancel()
	d.background.Wait()
	dA.background.Wait()
}

func TestOneDeviceOneRowAndSpoofCannotHideVerified(t *testing.T) {
	now := time.Now()
	d := &daemon{
		label:        "Mac",
		fixedAddress: "127.0.0.1:0",
		cert:         tls.Certificate{Certificate: [][]byte{[]byte("local")}},
		data:         db{Config: DaemonConfig{Visibility: visibilityEveryone, Listening: ListeningSettings{Asked: true, On: true}}},
	}
	d.live.mesh = []discovery.TailscaleCandidate{
		{Candidate: discovery.Candidate{Name: "pontus", Address: "100.64.0.9:49821"}},
	}
	d.live.scanned = []discovery.Candidate{
		{Address: "192.168.1.5:49821"},
		{Address: "192.168.1.6:49821"},
		{Address: "192.168.1.7:49821"},
	}
	d.live.peeked = map[string]peekedPin{
		"100.64.0.9:49821":  {pin: "pin-pontus", at: now, about: nearbyAbout{name: "pontus", device: "computer"}},
		"192.168.1.5:49821": {pin: "pin-alice", at: now, about: nearbyAbout{name: "Alice", device: "phone"}},
		"192.168.1.6:49821": {pin: "pin-mb1", at: now, about: nearbyAbout{name: "MacBook", device: "computer"}},
		"192.168.1.7:49821": {pin: "pin-mb2", at: now, about: nearbyAbout{name: "MacBook", device: "computer"}},
	}
	announced := []discovery.Candidate{
		{Name: "pontus", Address: "10.42.0.1:49821"},      // unverified duplicate of verified tailnet row -> drop
		{Name: "OnlyHotspot", Address: "10.42.0.2:49821"}, // unverified but only sign -> keep
		{Name: "Alice", Address: "10.42.0.3:49821"},       // spoofed unverified name -> drop; real Alice stays!
	}
	view := d.homeViewWithAnnounced("Mac", announced)
	got := map[string][]string{}
	for _, n := range view.Nearby {
		got[n.Name] = append(got[n.Name], n.Address)
	}
	if len(got["pontus"]) != 1 || got["pontus"][0] != "100.64.0.9:49821" {
		t.Fatalf("pontus rows = %v, want only verified tailnet row", got["pontus"])
	}
	if len(got["OnlyHotspot"]) != 1 || got["OnlyHotspot"][0] != "10.42.0.2:49821" {
		t.Fatalf("OnlyHotspot rows = %v, want unverified row kept", got["OnlyHotspot"])
	}
	if len(got["Alice"]) != 1 || got["Alice"][0] != "192.168.1.5:49821" {
		t.Fatalf("Alice rows = %v, want verified Alice preserved", got["Alice"])
	}
	if len(got["MacBook"]) != 2 {
		t.Fatalf("two distinct verified MacBooks collapsed: %v", got["MacBook"])
	}
}

func TestNudgeTailnetDepartureConnectsOnce(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	gotConn := make(chan struct{}, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			_ = c.Close()
			gotConn <- struct{}{}
		}
	}()
	d := &daemon{}
	d.live.tailnetChecked = map[string]time.Time{
		ln.Addr().String(): time.Now(),
	}
	d.nudgeTailnetDeparture()
	select {
	case <-gotConn:
	case <-time.After(time.Second):
		t.Fatal("departure nudge did not connect to recently checked tailnet address")
	}
}

// With no home screen open only Everyone nearby may greet the tailnet. In My
// devices a stranger there has nothing to learn, not even that it is running.
func TestMyDevicesDoesNotGreetTheTailnetUnseen(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	greeted := make(chan struct{}, 8)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
			greeted <- struct{}{}
		}
	}()
	cert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for mode, want := range map[string]bool{visibilityMine: false, visibilityEveryone: true} {
		ctx, cancel := context.WithCancel(context.Background())
		d := &daemon{cert: cert, runCtx: ctx, auto: &autoListener{open: map[string]*openListener{}}, data: db{Config: DaemonConfig{Visibility: mode}}}
		d.tailscaleInventory = tailscaleInventoryCache{refreshed: time.Now(), hasDevices: true, result: discovery.TailscaleInventory{Available: true,
			Candidates: []discovery.TailscaleCandidate{{Candidate: discovery.Candidate{Name: "Stranger", Address: ln.Addr().String()}}}}}
		d.onNetworksChanged(mode)
		d.background.Wait()
		cancel()
		if got := len(greeted) > 0; got != want {
			t.Errorf("%s: greeted a tailnet device: %v", mode, got)
		}
		for len(greeted) > 0 {
			<-greeted
		}
	}
}
