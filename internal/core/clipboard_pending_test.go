package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"deviceshare/internal/clipboard"
)

func TestClipboardPendingPairedPeekDeclineAndStale(t *testing.T) {
	a, b := startDaemonPair(t)
	cert, err := identity(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	c, tr := (&daemon{cert: cert}).clipboardPeerClient(b.status.Fingerprint)
	defer tr.CloseIdleConnections()
	otherCert, err := identity(canonicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	other, otherTransport := (&daemon{cert: otherCert}).clipboardPeerClient(b.status.Fingerprint)
	defer otherTransport.CloseIdleConnections()
	unpaired, err := http.NewRequest(http.MethodPost, peerURL(b.status.Address, peerClipboardPendingPath), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := other.Do(unpaired); err != nil {
		t.Fatal(err)
	} else if res.Body.Close(); res.StatusCode != http.StatusForbidden {
		t.Fatalf("unpaired certificate got %d past the trust gate", res.StatusCode)
	}
	post(t, b, "/v1/peers", Peer{Name: "C", Address: "127.0.0.1:12345", Fingerprint: fingerprint(otherCert.Certificate[0])}, 200)

	call := func(client *http.Client, path, raw string) clipboardPendingReply {
		t.Helper()
		r, err := http.NewRequest(http.MethodPost, peerURL(b.status.Address, path), strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		dec := json.NewDecoder(io.LimitReader(res.Body, 512))
		dec.DisallowUnknownFields()
		var reply clipboardPendingReply
		if res.StatusCode != 200 || dec.Decode(&reply) != nil || dec.Decode(new(any)) != io.EOF ||
			reply.State != "pending" && reply.Generation != "" {
			t.Fatal("unexpected clipboard output or metadata")
		}
		return reply
	}
	pending := func(client *http.Client) clipboardPendingReply { return call(client, peerClipboardPendingPath, "") }
	decline := func(client *http.Client, g string) string {
		return call(client, peerClipboardDeclinePath, fmt.Sprintf(`{"generation":%q}`, g)).State
	}
	offer := func(value string) string {
		t.Helper()
		var r struct {
			ID string `json:"offer_id"`
		}
		if json.Unmarshal(post(t, b, "/v1/clipboard/offer", map[string]string{"peer": "A", "format": "text", "text": value}, 200), &r) != nil || r.ID == "" {
			t.Fatal("offer failed")
		}
		return r.ID
	}
	rawState := func(target *testDaemon, path string) string {
		t.Helper()
		code, body := callControl(target, http.MethodGet, path, nil)
		if code != 200 {
			t.Fatalf("%s got %d", path, code)
		}
		return string(body)
	}
	beforeHistory := rawState(a, "/v1/clipboard/history")
	beforeTickets := rawState(b, clipboardFileRequestsPath)
	if pending(c).State != "unknown" {
		t.Fatal("empty offer reported pending")
	}
	senderOnly := offer("private fixture A")
	old := pending(c)
	if old.State != "pending" || !validReceivingFingerprint(old.Generation) || old.Generation == senderOnly || pending(c) != old {
		t.Fatal("peek consumed, leaked cancellation token, or mutated offer")
	}
	if pending(other).State != "unknown" || decline(other, old.Generation) != "unknown" {
		t.Fatal("paired non-recipient learned or declined another offer")
	}
	offer("private fixture B")
	current := pending(c)
	if current.State != "pending" || current.Generation == old.Generation || decline(c, old.Generation) != "unknown" || pending(c) != current {
		t.Fatal("old generation changed the replacement")
	}
	malformed := fmt.Sprintf(`{"generation":%q,"generation":%q}`, old.Generation, current.Generation)
	if call(c, peerClipboardDeclinePath, malformed).State != "unknown" || pending(c) != current {
		t.Fatal("duplicate generations acted")
	}
	if decline(c, current.Generation) != "declined" || decline(c, current.Generation) != "unknown" || pending(c).State != "unknown" {
		t.Fatal("decline was not exact and one-time")
	}
	if rawState(a, "/v1/clipboard/history") != beforeHistory || rawState(b, clipboardFileRequestsPath) != beforeTickets {
		t.Fatal("peek or decline changed history or tickets")
	}
	offer("private fixture race")
	generation := pending(c).Generation
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan string, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- decline(c, generation)
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	count := map[string]int{}
	for s := range results {
		count[s]++
	}
	if count["declined"] != 1 || count["unknown"] != 1 || pending(c).State != "unknown" {
		t.Fatalf("concurrent declines did not have a single winner: %v", count)
	}
	senderOnly = offer("private fixture C")
	held := pending(c)
	post(t, b, "/v1/clipboard/cancel", map[string]string{"offer_id": senderOnly}, 200)
	if pending(c).State != "unknown" || decline(c, held.Generation) != "unknown" {
		t.Fatal("sender cancel left generation usable")
	}
}

func TestClipboardPendingUnauthorizedAndExpiredLeaveStateUntouched(t *testing.T) {
	cert := []byte("synthetic paired TLS identity")
	pin := fingerprint(cert)
	d := daemon{inbound: make(chan struct{}, 1), data: db{Peers: map[string]Peer{"A": {Fingerprint: pin}}}}
	o := &clipboardOffer{pin: pin, peer: "A", pendingGeneration: random(), expires: time.Now().Add(-time.Second)}
	d.clipboardOffer = o
	check := func(tlsState *tls.ConnectionState, ctx context.Context) {
		r := httptest.NewRequest(http.MethodPost, peerClipboardPendingPath, nil).WithContext(ctx)
		r.TLS = tlsState
		result := httptest.NewRecorder()
		d.receiveClipboardPending(result, r)
		if strings.TrimSpace(result.Body.String()) != `{"state":"unknown"}` || d.clipboardOffer != o {
			t.Fatal("unauthorized, expired, or canceled peek touched the offer")
		}
	}
	check(nil, t.Context())
	tlsState := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
	check(tlsState, t.Context())
	o.expires = time.Now().Add(time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	check(tlsState, ctx)
	d.data.Config.Clipboard.MaxPayloadBytes = 1
	o.png = make([]byte, 2)
	check(tlsState, t.Context())
	o.png = nil
	o.fileRef = &clipboardFileRef{}
	o.meta = clipboard.Metadata{Size: 2}
	check(tlsState, t.Context())
	o.fileRef = nil
	delete(d.data.Peers, "A")
	check(tlsState, t.Context())
}
