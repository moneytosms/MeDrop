package core

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

func makeLocalBatchTestRequest() localCreateBatchRequest {
	zero, two := int64(0), int64(2)
	digest := strings.Repeat("b", 64)
	return localCreateBatchRequest{Peer: "peer", Pin: strings.Repeat("a", 64), localCreateBatchPlan: localCreateBatchPlan{
		Grant: "test", Revision: strings.Repeat("e", 64),
		Items: []localCreateBatchItem{{Path: "first.txt", Size: &zero, Digest: digest}, {Path: "second.txt", Size: &two, Digest: digest}},
	}}
}

func TestLocalCreateBatchSelectionAndStrictWire(t *testing.T) {
	q := makeLocalBatchTestRequest()
	if !validLocalCreateBatch(q.localCreateBatchPlan) {
		t.Fatal("valid multi-file plan refused")
	}
	for _, invalid := range []func(*localCreateBatchRequest){
		func(q *localCreateBatchRequest) { q.Items = q.Items[:1] },
		func(q *localCreateBatchRequest) { q.Items[0].Path = "nested/a" },
		func(q *localCreateBatchRequest) { q.Items[0].Path = q.Items[1].Path },
		func(q *localCreateBatchRequest) { q.Items[0].Size = nil },
		func(q *localCreateBatchRequest) { *q.Items[0].Size = syncCreateMaxBytes },
	} {
		q := makeLocalBatchTestRequest()
		invalid(&q)
		if validLocalCreateBatch(q.localCreateBatchPlan) {
			t.Fatal("invalid plan accepted")
		}
	}
	const valid = `{"created":true}`
	for _, body := range []string{
		valid, `{"Created":true}`, `{"created":false,"created":true}`,
		`{"created":true,"extra":true}`, valid + valid,
	} {
		var a struct {
			Created bool `json:"created"`
		}
		if got := decodeLocalBatchJSON([]byte(body), &a); got != (body == valid) {
			t.Fatalf("unexpected decode result for %q: %t", body, got)
		}
	}
}

func TestLocalCreateBatchOrderCapacityAndAbort(t *testing.T) {
	now := time.Now()
	makeTicket := func() *localCreateBatchTicket {
		return &localCreateBatchTicket{selection: makeLocalBatchTestRequest(), expires: now.Add(time.Minute)}
	}
	var s localCreateBatches
	for i := range localBatchLimit {
		if !s.reserve(now) || !s.finishPrepare(string(rune('a'+i)), makeTicket()) {
			t.Fatal("unexpected full broker")
		}
	}
	if s.reserve(now) {
		t.Fatal("accepted too many plans")
	}
	if _, ok := s.take("a", 1, 2, now); ok {
		t.Fatal("accepted skipped index")
	}
	if _, ok := s.take("a", 0, 0, now); ok {
		t.Fatal("out-of-order plan retry accepted")
	}
	p, ok := s.take("b", 0, 0, now)
	if !ok {
		t.Fatal("current item not claimed")
	}
	if _, ok := s.take("b", 1, 2, now); ok {
		t.Fatal("parallel item claimed")
	}
	s.finishItem("b", p, true, now)
	if _, ok := s.take("b", 1, 2, now); ok {
		t.Fatal("ambiguous sequence resurrected")
	}
	p, ok = s.take("c", 0, 0, now)
	if !ok {
		t.Fatal("current item not claimed")
	}
	s.finishItem("c", p, true, now)
	p, ok = s.take("c", 1, 2, now)
	if !ok {
		t.Fatal("did not advance after ack")
	}
	s.finishItem("c", p, true, now)
	if _, ok := s.take("c", 1, 2, now); ok {
		t.Fatal("completed item replayed")
	}
	if _, ok := s.take("d", 0, 0, now.Add(time.Minute)); ok {
		t.Fatal("expired plan accepted")
	}
}

func TestLocalCreateBatchBrokerPinnedForwardingAndAmbiguousStop(t *testing.T) {
	if !guardedCreateSupported {
		t.Skip("reviewed batch is Linux-only")
	}
	sender, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q := makeLocalBatchTestRequest()
	q.Pin = fingerprint(receiver.Certificate[0])
	peerToken := strings.Repeat("d", 64)
	ids := []string{strings.Repeat("1", 32), strings.Repeat("2", 32)}
	var badAck syncatomic.Bool
	var sends syncatomic.Int32
	peer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 || fingerprint(r.TLS.PeerCertificates[0].Raw) != fingerprint(sender.Certificate[0]) {
			t.Error("sender identity not presented")
			http.Error(w, "not paired", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case localPeerPrepareBatch:
			var plan localCreateBatchPlan
			wire, err := io.ReadAll(io.LimitReader(r.Body, localBatchJSONLimit+1))
			if r.Method != http.MethodPost || err != nil || len(wire) > localBatchJSONLimit ||
				!decodeLocalBatchJSON(wire, &plan) || !sameLocalCreateBatch(plan, q.localCreateBatchPlan) {
				t.Error("wrong batch prepare")
				http.Error(w, "bad plan", http.StatusBadRequest)
				return
			}
			emit(w, localCreateBatchOffer{plan, peerToken, time.Now().Add(time.Minute), ids})
		case localPeerApplyBatch:
			sends.Add(1)
			idx := r.Header.Get(localBatchIndexHeader)
			want := ""
			if idx == "1" {
				want = "ok"
			}
			payload, err := io.ReadAll(r.Body)
			if r.Method != http.MethodPut || r.Header.Get(syncCreateTokenHeader) != peerToken ||
				(idx != "0" && idx != "1") || r.ContentLength != int64(len(want)) || err != nil || string(payload) != want {
				t.Errorf("wrong batch upload: index %q bytes %q, error %v", idx, payload, err)
			}
			w.WriteHeader(http.StatusCreated)
			if badAck.Load() {
				_, _ = io.WriteString(w, `{"created":false,"created":true}`)
				return
			}
			_, _ = io.WriteString(w, `{"created":true}`)
		default:
			t.Errorf("unexpected fallback route: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	peer.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{receiver}, ClientAuth: tls.RequireAnyClientCert}
	peer.StartTLS()
	defer peer.Close()

	d := &daemon{cert: sender, data: db{Peers: map[string]Peer{
		q.Peer: {Name: q.Peer, Address: peer.Listener.Addr().String(), Fingerprint: q.Pin},
	}}}
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { d.control(w, r, Peer{}) }))
	defer control.Close()
	prepare := func() string {
		t.Helper()
		b, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		res, err := control.Client().Post(control.URL+localPrepareCreateBatch, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		reply, err := io.ReadAll(io.LimitReader(res.Body, 4096))
		if err != nil {
			t.Fatal(err)
		}
		var offer struct {
			localCreateBatchRequest
			Token   string    `json:"token"`
			Expires time.Time `json:"expires_at"`
			IDs     []string  `json:"result_ids"`
		}
		if res.StatusCode != http.StatusOK || json.Unmarshal(reply, &offer) != nil ||
			!validReceivingFingerprint(offer.Token) || offer.Token == peerToken ||
			offer.Pin != q.Pin || offer.Peer != q.Peer || !sameLocalCreateBatch(offer.localCreateBatchPlan, q.localCreateBatchPlan) ||
			!validLocalBatchResultIDs(offer.IDs, 2) || !time.Now().Before(offer.Expires) {
			t.Fatalf("bad local prepare status %d: %s", res.StatusCode, reply)
		}
		return offer.Token
	}
	apply := func(token, idx, body string, expected int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPut, control.URL+localApplyCreateBatch, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(syncCreateTokenHeader, token)
		req.Header.Set(localBatchIndexHeader, idx)
		res, err := control.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != expected {
			t.Fatalf("wrong apply status: %d, expected %d", res.StatusCode, expected)
		}
	}

	token := prepare()
	apply(token, "0", "", http.StatusCreated)
	apply(token, "1", "ok", http.StatusCreated)
	apply(token, "1", "ok", http.StatusConflict)
	token = prepare()
	badAck.Store(true)
	apply(token, "0", "", http.StatusConflict)
	apply(token, "1", "ok", http.StatusConflict)
	token = prepare()
	d.mu.Lock()
	delete(d.data.Peers, q.Peer)
	d.mu.Unlock()
	apply(token, "0", "", http.StatusConflict)
	if got := sends.Load(); got != 3 {
		t.Fatalf("expected exactly three outbound uploads, got %d", got)
	}
}

func TestLocalCreateBatchDismissDoesNotInterruptClaimedItem(t *testing.T) {
	now := time.Now()
	p := &localCreateBatchTicket{selection: makeLocalBatchTestRequest(), expires: now.Add(time.Minute)}
	var s localCreateBatches
	if !s.reserve(now) || !s.finishPrepare("fixture", p) {
		t.Fatal("did not prepare")
	}
	claimed, ok := s.take("fixture", 0, 0, now)
	if !ok || claimed != p {
		t.Fatal("did not claim")
	}
	if s.cancelIdle("fixture") != nil || p.aborted || !p.inFlight {
		t.Fatal("dismissal changed active plan")
	}
	s.finishItem("fixture", p, true, now)
	if s.cancelIdle("fixture") != p || s.cancelIdle("fixture") != nil {
		t.Fatal("idle dismissal did not release exact ticket")
	}
	if _, ok := s.take("fixture", 1, 2, now); ok {
		t.Fatal("dismissed suffix was replayed")
	}
}

func TestCancelSyncBatchTokenStrict(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*http.Request)
		valid bool
	}{
		{"valid", func(*http.Request) {}, true},
		{"missing", func(r *http.Request) { r.Header.Del(syncCreateTokenHeader) }, false},
		{"duplicate", func(r *http.Request) { r.Header.Add(syncCreateTokenHeader, strings.Repeat("a", 64)) }, false},
		{"item-index", func(r *http.Request) { r.Header.Set(syncCreateBatchIndexHeader, "0") }, false},
		{"body", func(r *http.Request) { r.ContentLength = 1 }, false},
		{"chunked", func(r *http.Request) { r.TransferEncoding = []string{"chunked"} }, false},
		{"malformed", func(r *http.Request) { r.Header.Set(syncCreateTokenHeader, "not-a-token") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodDelete, "https://localhost"+peerSyncPrepareBatchPath, nil)
			r.Header.Set(syncCreateTokenHeader, strings.Repeat("a", 64))
			tc.edit(r)
			if _, ok := cancelSyncBatchToken(r); ok != tc.valid {
				t.Fatal("wrong dismissal validation")
			}
		})
	}
}
