package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"deviceshare/internal/paircard"
)

// startAlone runs a daemon that trusts nobody yet.
func startAlone(t *testing.T, name, listen string) *testDaemon {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dir := canonicalTempDir(t)
	done := make(chan error, 1)
	go func() { done <- Run(ctx, dir, listen, name) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("daemon %s exit: %v", name, err)
			}
		case <-time.After(8 * time.Second):
			t.Errorf("timed out stopping daemon %s", name)
		}
	})
	d := &testDaemon{dir: dir}
	waitFor(t, "daemon "+name, func() bool {
		a, ae := os.ReadFile(filepath.Join(dir, "control.addr"))
		tok, te := os.ReadFile(filepath.Join(dir, "control.token"))
		d.addr, d.token = string(a), string(tok)
		return ae == nil && te == nil
	})
	d.status = getStatus(t, d)
	return d
}

func pairing(t *testing.T, d *testDaemon) pairView {
	t.Helper()
	if v := controlJSON[homeView](t, d, "/v1/home").Pairing; v != nil {
		return *v
	}
	return pairView{}
}

func startPair(t *testing.T, a, b *testDaemon) (pairView, pairView) {
	t.Helper()
	post(t, a, "/v1/pair/nearby/start", map[string]string{"address": b.status.Address, "name": "B"}, 200)
	waitFor(t, "both codes", func() bool { return pairing(t, a).State == pairCompare && pairing(t, b).State == pairCompare })
	return pairing(t, a), pairing(t, b)
}

func TestMatchingCodePairsBothWays(t *testing.T) {
	a, b := startAlone(t, "A", "127.0.0.1:0"), startAlone(t, "B's Mac.local", "127.0.0.1:0")
	va, vb := startPair(t, a, b)
	if va.Code != vb.Code || len(va.Code) != 6 || va.Incoming || !vb.Incoming || va.Name != "B's Mac" || vb.Name != "A" {
		t.Fatalf("screens disagree: %+v %+v", va, vb)
	}
	// One side alone is not enough.
	post(t, a, "/v1/pair/nearby/confirm", map[string]string{"id": va.ID, "mode": "automatic"}, 200)
	time.Sleep(2 * pairPoll)
	if len(controlJSON[[]Peer](t, a, "/v1/peers")) != 0 || len(controlJSON[[]Peer](t, b, "/v1/peers")) != 0 {
		t.Fatal("trusted before both people accepted")
	}
	post(t, b, "/v1/pair/nearby/confirm", map[string]string{"id": vb.ID, "mode": "manual"}, 200)
	waitFor(t, "trust on both sides", func() bool {
		return len(controlJSON[homeView](t, a, "/v1/home").People) == 1 && len(controlJSON[homeView](t, b, "/v1/home").People) == 1
	})
	pa, pb := controlJSON[homeView](t, a, "/v1/home").People[0], controlJSON[homeView](t, b, "/v1/home").People[0]
	if pa.Fingerprint != b.status.Fingerprint || pb.Fingerprint != a.status.Fingerprint || !pa.Mine || pb.Mine {
		t.Fatalf("wrong device or kind: %+v %+v", pa, pb)
	}
	// The saved addresses work in both directions.
	post(t, a, "/v1/send", map[string]any{"peer": "B's Mac", "kind": "text", "text": "hi"}, 202)
	waitFor(t, "a request on B", func() bool { return len(controlJSON[homeView](t, b, "/v1/home").Incoming) == 1 })
	post(t, b, "/v1/send", map[string]any{"peer": "A", "kind": "text", "text": "hello"}, 202)
	waitFor(t, "delivery to A", func() bool { return len(controlJSON[homeView](t, a, "/v1/home").Received) == 1 })
	waitFor(t, "presence", func() bool { return controlJSON[homeView](t, b, "/v1/home").People[0].Presence == "ready" })
}

func TestJustPairedDevicesShowReadyAtOnce(t *testing.T) {
	a, b := startAlone(t, "A", "127.0.0.1:0"), startAlone(t, "B", "127.0.0.1:0")
	va, vb := startPair(t, a, b)
	started := time.Now()
	post(t, a, "/v1/pair/nearby/confirm", map[string]string{"id": va.ID, "mode": "automatic"}, 200)
	time.Sleep(2 * pairPoll)
	post(t, b, "/v1/pair/nearby/confirm", map[string]string{"id": vb.ID, "mode": "automatic"}, 200)
	for _, d := range []*testDaemon{a, b} {
		waitFor(t, "the new device", func() bool {
			people := controlJSON[homeView](t, d, "/v1/home").People
			return len(people) == 1 && people[0].Presence == "ready"
		})
	}
	if took := time.Since(started); took > homeRefresh/2 {
		t.Fatalf("shown after %v", took)
	}
}

func TestPairingCanBeRefusedByEitherSide(t *testing.T) {
	a, b := startAlone(t, "A", "127.0.0.1:0"), startAlone(t, "B", "127.0.0.1:0")
	va, vb := startPair(t, a, b)
	post(t, a, "/v1/pair/nearby/confirm", map[string]string{"id": va.ID, "mode": "automatic"}, 200)
	post(t, b, "/v1/pair/nearby/cancel", map[string]string{"id": vb.ID}, 200)
	waitFor(t, "A to hear the refusal", func() bool { return pairing(t, a).State == pairDeclined })

	va, vb = startPair(t, a, b)
	post(t, b, "/v1/pair/nearby/confirm", map[string]string{"id": vb.ID, "mode": "automatic"}, 200)
	post(t, a, "/v1/pair/nearby/cancel", map[string]string{"id": va.ID}, 200)
	waitFor(t, "B to hear the refusal", func() bool { return pairing(t, b).State == pairDeclined })
	if len(controlJSON[[]Peer](t, a, "/v1/peers"))+len(controlJSON[[]Peer](t, b, "/v1/peers")) != 0 {
		t.Fatal("a refused device was trusted")
	}
	post(t, b, "/v1/pair/nearby/confirm", map[string]string{"id": vb.ID, "mode": "automatic"}, 409)
}

func TestPairingPinsCertificateAcrossCommitRevealAndFinish(t *testing.T) {
	a, b, stranger := startAlone(t, "A", "127.0.0.1:0"), startAlone(t, "B", "127.0.0.1:0"), startAlone(t, "Stranger", "127.0.0.1:0")
	aCert, err := identity(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	strangerCert, err := identity(stranger.dir)
	if err != nil {
		t.Fatal(err)
	}
	call := func(cert tls.Certificate, step string, body any) (int, pairHello) {
		t.Helper()
		wire, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, InsecureSkipVerify: true}}
		defer tr.CloseIdleConnections()
		client := &http.Client{Transport: tr, Timeout: 2 * time.Second}
		req, err := http.NewRequest(http.MethodPost, peerURL(b.status.Address, pairPathPrefix+step), bytes.NewReader(wire))
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var hello pairHello
		_ = json.NewDecoder(res.Body).Decode(&hello)
		return res.StatusCode, hello
	}
	nonce := newNonce()
	commit := pairCommit(nonce)
	if status, _ := call(aCert, "reveal", pairReveal{ID: "out-of-order"}); status != http.StatusNotFound {
		t.Fatalf("reveal before start answered %d", status)
	}
	status, hello := call(aCert, "start", pairHello{Name: "A", Commit: hex.EncodeToString(commit[:])})
	if status != http.StatusOK || hello.ID == "" || hello.Nonce == "" {
		t.Fatalf("start status %d: %+v", status, hello)
	}
	if status, _ = call(strangerCert, "reveal", pairReveal{ID: hello.ID, Nonce: hex.EncodeToString(nonce[:])}); status != http.StatusNotFound {
		t.Fatalf("different certificate revealed the nonce: %d", status)
	}
	wrong := newNonce()
	if status, _ = call(aCert, "reveal", pairReveal{ID: hello.ID, Nonce: hex.EncodeToString(wrong[:])}); status != http.StatusBadRequest {
		t.Fatalf("different nonce answered %d", status)
	}
	if len(controlJSON[[]Peer](t, b, "/v1/peers")) != 0 {
		t.Fatal("invalid reveal added trust")
	}
	// A fresh session proves the rejected certificate and nonce did not produce a code.
	nonce = newNonce()
	commit = pairCommit(nonce)
	status, hello = call(aCert, "start", pairHello{Name: "A", Commit: hex.EncodeToString(commit[:])})
	if status != http.StatusOK {
		t.Fatalf("fresh start status %d", status)
	}
	if status, _ = call(aCert, "reveal", pairReveal{ID: hello.ID, Nonce: hex.EncodeToString(nonce[:])}); status != http.StatusOK {
		t.Fatalf("matching reveal status %d", status)
	}
	if status, _ = call(aCert, "reveal", pairReveal{ID: hello.ID, Nonce: hex.EncodeToString(nonce[:])}); status != http.StatusNotFound {
		t.Fatalf("replayed reveal answered %d", status)
	}
	if status, _ = call(aCert, "start", pairHello{Name: "second pairing", Commit: hex.EncodeToString(commit[:])}); status != http.StatusConflict {
		t.Fatalf("overlapping pairing answered %d", status)
	}
	if status, _ = call(strangerCert, "finish", pairFinish{ID: hello.ID, Confirmed: true}); status != http.StatusNotFound {
		t.Fatalf("different certificate confirmed finish: %d", status)
	}
	if len(controlJSON[[]Peer](t, b, "/v1/peers")) != 0 {
		t.Fatal("certificate swap added trust")
	}
}

func TestPairingTimeoutClearsUnilateralState(t *testing.T) {
	now := time.Now()
	for _, incoming := range []bool{false, true} {
		p := nearbyPairing{session: &pairSession{incoming: incoming, state: pairWaiting, code: "123456", deadline: now.Add(-time.Second)}}
		p.expireLocked(now)
		if p.session != nil {
			t.Fatal("expired one-sided pairing remained live")
		}
		wantStrikes := 0
		if incoming {
			wantStrikes = 1
		}
		if len(p.strikes) != wantStrikes {
			t.Fatalf("incoming=%v strikes=%d want=%d", incoming, len(p.strikes), wantStrikes)
		}
	}
}

func TestRestartAfterOneConfirmationDoesNotTrustEitherSide(t *testing.T) {
	type instance struct {
		d       *testDaemon
		cancel  context.CancelFunc
		done    chan error
		stopped bool
	}
	start := func(dir, name string) *instance {
		ctx, cancel := context.WithCancel(context.Background())
		i := &instance{d: &testDaemon{dir: dir}, cancel: cancel, done: make(chan error, 1)}
		go func() { i.done <- Run(ctx, dir, "127.0.0.1:0", name) }()
		waitFor(t, "daemon control socket", func() bool {
			addr, ae := os.ReadFile(filepath.Join(dir, "control.addr"))
			token, te := os.ReadFile(filepath.Join(dir, "control.token"))
			i.d.addr, i.d.token = string(addr), string(token)
			return ae == nil && te == nil
		})
		i.d.status = getStatus(t, i.d)
		t.Cleanup(func() {
			if !i.stopped {
				i.cancel()
				if err := <-i.done; err != nil {
					t.Errorf("daemon %s exit: %v", name, err)
				}
			}
		})
		return i
	}
	stop := func(i *instance) {
		i.stopped = true
		i.cancel()
		select {
		case err := <-i.done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("timed out stopping daemon")
		}
	}
	a := start(canonicalTempDir(t), "A")
	bDir := canonicalTempDir(t)
	b := start(bDir, "B")
	va, _ := startPair(t, a.d, b.d)
	post(t, a.d, "/v1/pair/nearby/confirm", map[string]string{"id": va.ID, "mode": "automatic"}, 200)
	if len(controlJSON[[]Peer](t, a.d, "/v1/peers")) != 0 || len(controlJSON[[]Peer](t, b.d, "/v1/peers")) != 0 {
		t.Fatal("one confirmation was sufficient before restart")
	}
	stop(b)
	b = start(bDir, "B")
	waitFor(t, "one-sided pairing to fail harmlessly", func() bool {
		return pairing(t, a.d).State == pairFailed
	})
	if len(controlJSON[[]Peer](t, a.d, "/v1/peers")) != 0 || len(controlJSON[[]Peer](t, b.d, "/v1/peers")) != 0 {
		t.Fatal("restart converted one confirmation into trust")
	}
}

func TestFiftyFreshStrangersLeaveOneBoundedPairingAndDoNotBlockLater(t *testing.T) {
	d := &daemon{label: "target", fixedAddress: "127.0.0.1:47101", cert: tls.Certificate{Certificate: [][]byte{[]byte("local identity")}}}
	call := func(pin, step string, body any) (int, pairHello) {
		t.Helper()
		wire, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "https://local"+pairPathPrefix+step, bytes.NewReader(wire))
		r.RemoteAddr = "192.168.1.9:47101"
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: []byte(pin)}}}
		w := httptest.NewRecorder()
		d.receivePairing(w, r, pin)
		var hello pairHello
		_ = json.Unmarshal(w.Body.Bytes(), &hello)
		return w.Code, hello
	}
	statuses := make(chan int, 50)
	var wg sync.WaitGroup
	for range 50 {
		nonce := newNonce()
		commit := pairCommit(nonce)
		der, _, err := newCertificate()
		if err != nil {
			t.Fatal(err)
		}
		certificate, err := x509.ParseCertificate(der)
		if err != nil || validCert([][]byte{der}) != nil {
			t.Fatalf("fresh stranger certificate invalid: %v", err)
		}
		pin := fingerprint(der)
		wire, err := json.Marshal(pairHello{Name: "stranger", Commit: hex.EncodeToString(commit[:])})
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodPost, "https://local"+pairPathPrefix+"start", bytes.NewReader(wire))
			r.RemoteAddr = "192.168.1.9:47101"
			r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{certificate}}
			w := httptest.NewRecorder()
			d.receivePairing(w, r, pin)
			statuses <- w.Code
		}()
	}
	wg.Wait()
	close(statuses)
	for status := range statuses {
		if status != http.StatusOK {
			t.Fatalf("stranger request status %d", status)
		}
	}
	if d.nearby.session == nil || !d.nearby.session.incoming || d.pairingView() != nil || len(d.nearby.strikes) != 0 {
		t.Fatal("strangers created visible or unbounded pairing state")
	}
	nonce := newNonce()
	commit := pairCommit(nonce)
	pin := fingerprint([]byte("real later peer"))
	status, hello := call(pin, "start", pairHello{Name: "real", Commit: hex.EncodeToString(commit[:])})
	if status != http.StatusOK {
		t.Fatalf("real request blocked after flood: %d", status)
	}
	if status, _ := call(pin, "reveal", pairReveal{ID: hello.ID, Nonce: hex.EncodeToString(nonce[:])}); status != http.StatusOK {
		t.Fatalf("real reveal after flood: %d", status)
	}
	if view := d.pairingView(); view == nil || view.Name != "real" || len(view.Code) != 6 {
		t.Fatalf("real request did not reach the screen: %+v", view)
	}
}

func TestPairingByScannedCardChecksTheIdentity(t *testing.T) {
	a, b, c := startAlone(t, "A", "127.0.0.1:0"), startAlone(t, "B", "127.0.0.1:0"), startAlone(t, "C", "127.0.0.1:0")
	card := func(d *testDaemon) string {
		t.Helper()
		raw := post(t, d, "/v1/pair/nearby/card", map[string]string{}, 200)
		_, rest, _ := strings.Cut(string(raw), `"card":"`)
		text, _, _ := strings.Cut(rest, `"`)
		return strings.ReplaceAll(text, `\u0026`, "&")
	}
	// C's card, but pointing at B: another device answers at that address.
	swapped := strings.Replace(card(c), strings.TrimPrefix(c.status.Address, "127.0.0.1:"), strings.TrimPrefix(b.status.Address, "127.0.0.1:"), 1)
	post(t, a, "/v1/pair/nearby/start", map[string]string{"card": swapped}, 200)
	waitFor(t, "a refusal", func() bool { return pairing(t, a).State == pairFailed })
	if got := pairing(t, a).Reason; got != "a different device answered" {
		t.Fatalf("reason %q", got)
	}
	post(t, a, "/v1/pair/nearby/start", map[string]string{"card": card(b)}, 200)
	waitFor(t, "the code", func() bool { return pairing(t, a).State == pairCompare })
}

func TestStrangersCanOnlyAskToPair(t *testing.T) {
	a, b := startAlone(t, "A", "127.0.0.1:0"), startAlone(t, "B", "127.0.0.1:0")
	cert, err := identity(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, InsecureSkipVerify: true}}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	do := func(method, path, body string) int {
		t.Helper()
		req, _ := http.NewRequest(method, peerURL(b.status.Address, path), strings.NewReader(body))
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		_, _ = io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	paths := []string{
		"/", peerReachabilityPath, peerDeviceInfoPath, peerTailscaleHintsPath,
		"/peer/v1/sync", peerSyncCreateReviewPath, peerSyncPrepareCreatePath, peerSyncApplyCreatePath,
		peerSyncPrepareBatchPath, peerSyncApplyBatchPath, peerSyncCreateResultPath,
		"/peer/v1/clipboard/pull", peerClipboardFileRequestPath, peerClipboardSourceNoticePath, peerClipboardSourceAcceptPath,
		peerPendingRichInspect, peerPendingRichAccept, peerClipboardPendingPath, peerClipboardDeclinePath, peerClipboardAcceptPendingPath,
		"/peer/v1/" + strings.Repeat("a", 64) + "-0", "/peer/v1/pair", "/peer/v1/pair/claim", "/peer/v1/pair/../sync",
	}
	for _, path := range paths {
		for _, method := range []string{"GET", "HEAD", "PUT", "POST"} {
			if got := do(method, path, ""); got != http.StatusForbidden && got != http.StatusNotFound {
				t.Fatalf("%s %s answered %d to a stranger", method, path, got)
			}
		}
	}
	if got := do("POST", pairPathPrefix+"finish", `{"id":"x","confirmed":true,"cancelled":false}`); got != http.StatusNotFound {
		t.Fatalf("finish without a request answered %d", got)
	}
	// A random value that does not match its commitment never shows a code.
	if got := do("POST", pairPathPrefix+"start", `{"name":"x","commit":"`+strings.Repeat("0", 64)+`"}`); got != http.StatusOK {
		t.Fatalf("start answered %d", got)
	}
	if pairing(t, b).State != "" {
		t.Fatal("a request without a code reached the screen")
	}
	// Requests nobody accepts stop getting through.
	for range pairStrikeLimit {
		_, vb := startPair(t, a, b)
		post(t, b, "/v1/pair/nearby/cancel", map[string]string{"id": vb.ID}, 200)
	}
	post(t, a, "/v1/pair/nearby/start", map[string]string{"address": b.status.Address}, 200)
	waitFor(t, "the limit", func() bool { return pairing(t, a).State == pairFailed })
}

func TestPairCodeDependsOnEverything(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	n, m := [32]byte{1}, [32]byte{2}
	base := pairCode(a, b, n, m)
	for _, other := range []string{pairCode(b, a, n, m), pairCode(a, b, m, n), pairCode(a, b, n, [32]byte{3}), pairCode(a, strings.Repeat("c", 64), n, m)} {
		if other == base {
			t.Fatal("changing an input kept the code")
		}
	}
}

func TestReachableEndpointsStayPrivate(t *testing.T) {
	seen := netip.MustParseAddr("192.168.1.9")
	got := reachableEndpoints(seen, []string{"100.64.0.3:49821", "8.8.8.8:49821", "127.0.0.1:22", "example.com:1", "192.168.1.9:50000"})
	if !slices.Equal(got, []string{"192.168.1.9:50000", "100.64.0.3:49821"}) {
		t.Fatalf("%v", got)
	}
	if got := reachableEndpoints(seen, nil); !slices.Equal(got, []string{"192.168.1.9:49821"}) {
		t.Fatalf("%v", got)
	}
}

func TestPairingTriesEveryAddressOfTheCard(t *testing.T) {
	a, b := startAlone(t, "A", "127.0.0.1:0"), startAlone(t, "B", "127.0.0.1:0")
	dead, err := net.Listen("tcp", "127.0.0.1:0") // accepts and never answers, like a blocked network
	if err != nil {
		t.Fatal(err)
	}
	defer dead.Close()
	card, err := paircard.EncodeAll(paircard.Card{Name: "B", Address: dead.Addr().String(), Fingerprint: b.status.Fingerprint}, paircard.Extra{Others: []string{b.status.Address}})
	if err != nil {
		t.Fatal(err)
	}
	post(t, a, "/v1/pair/nearby/start", map[string]string{"card": card}, 200)
	waitFor(t, "the code", func() bool { return pairing(t, a).State == pairCompare && pairing(t, b).State == pairCompare })
}

func TestOtherPairAddressesStayPrivate(t *testing.T) {
	got := otherPairAddresses("192.168.1.2:47101", []string{"192.168.1.2:47101", "100.100.1.2:47101", "8.8.8.8:47101", "127.0.0.1:22", "nonsense", "100.100.1.2:47101"})
	if !slices.Equal(got, []string{"100.100.1.2:47101"}) {
		t.Fatalf("kept %v", got)
	}
}

func TestCardForADirectLinkNeedsNoNetwork(t *testing.T) {
	d := &daemon{auto: &autoListener{}, dir: canonicalTempDir(t)}
	var err error
	if d.cert, err = identity(d.dir); err != nil {
		t.Fatal(err)
	}
	d.data.Config.SelfName = "A"
	ask := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		d.controlNearbyPairing(w, httptest.NewRequest(http.MethodPost, "/v1/pair/nearby/card", strings.NewReader(body)))
		return w
	}
	if w := ask(`{}`); w.Code != http.StatusConflict {
		t.Fatalf("without a network: %d", w.Code)
	}
	w := ask(`{"direct":true,"wifi":"DIRECT-ab-MeDrop:abcdefgh12345678"}`)
	var got struct{ Card string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if card, err := paircard.Parse(got.Card); err != nil || !strings.HasPrefix(card.Address, directHost+":") {
		t.Fatalf("%v %v", card, err)
	}
}

// Two phones on separate networks can have the same address, so the first
// answer there is the phone itself until they are linked.
func TestPairingLooksPastItself(t *testing.T) {
	a, b := startAlone(t, "A", "127.0.0.1:0"), startAlone(t, "B", "127.0.0.1:0")
	card, err := paircard.EncodeAll(paircard.Card{Name: "B", Address: a.status.Address, Fingerprint: b.status.Fingerprint}, paircard.Extra{Others: []string{b.status.Address}})
	if err != nil {
		t.Fatal(err)
	}
	post(t, a, "/v1/pair/nearby/start", map[string]string{"card": card}, 200)
	waitFor(t, "the code", func() bool { return pairing(t, a).State == pairCompare })
}
