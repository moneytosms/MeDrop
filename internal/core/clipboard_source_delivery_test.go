package core

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"deviceshare/internal/clipboard"
)

func TestExplicitSourceDeliveryPaired(t *testing.T) {
	a, b := startDaemonPair(t)
	post(t, a, clipboardAutoPath, map[string]string{"action": "select", "peer": "B", "fingerprint": b.status.Fingerprint}, 200)
	post(t, a, "/v1/config", map[string]any{"clipboard": map[string]bool{"auto_sync": true}}, 200)
	post(t, a, clipboardAutoPath, map[string]string{"action": "resume"}, 200)
	type offerReceipt struct {
		State        string
		AutoDelivery string `json:"auto_delivery"`
	}
	prepare := func(kind string) string {
		t.Helper()
		var v struct{ Ticket string }
		if json.Unmarshal(post(t, a, clipboardSourcePath, map[string]string{"action": kind, "peer": "B", "fingerprint": b.status.Fingerprint}, 200), &v) != nil || !validClipboardAutoPin(v.Ticket) {
			t.Fatal("prepare failed")
		}
		return v.Ticket
	}
	offer := func(kind, text, delivery string) {
		t.Helper()
		var result offerReceipt
		if json.Unmarshal(post(t, a, clipboardSourcePath, map[string]string{"action": "offer", "ticket": prepare(kind), "text": text}, 200), &result) != nil || result.State != "offered" || result.AutoDelivery != delivery {
			t.Fatalf("source delivery state %q/%q", result.State, result.AutoDelivery)
		}
	}
	pull := func(status int, text string) {
		t.Helper()
		raw := post(t, b, "/v1/clipboard/pull", map[string]string{"peer": "A"}, status)
		if status == 200 {
			var q clipboardReply
			if json.Unmarshal(raw, &q) != nil || q.Text != text {
				t.Fatal("wrong remaining manual offer")
			}
		}
	}
	receive := func(q map[string]string, want int) []byte {
		t.Helper()
		return post(t, b, clipboardSourceReceivePath, q, want)
	}
	status := func() clipboardSourceReceiveStatus {
		t.Helper()
		var q clipboardSourceReceiveStatus
		if json.Unmarshal(receive(map[string]string{"action": "status"}, 200), &q) != nil || q.Runtime != "volatile_application_inbox" {
			t.Fatal("bad receive status")
		}
		return q
	}
	enable := func() {
		t.Helper()
		receive(map[string]string{"action": "enable", "peer": "A", "fingerprint": a.status.Fingerprint, "format": "text"}, 200)
	}
	pause := func() {
		t.Helper()
		receive(map[string]string{"action": "pause", "peer": "A", "fingerprint": a.status.Fingerprint}, 200)
	}
	read := func(gen, text string, want int) {
		t.Helper()
		data := receive(map[string]string{"action": "read", "generation": gen}, want)
		if want == 200 {
			var q struct {
				Text       string
				Generation string
				clipboard.Metadata
			}
			if json.Unmarshal(data, &q) != nil || q.Generation != gen || q.Text != text || !q.Metadata.Verify(q.Text) {
				t.Fatal("wrong exact volatile item")
			}
		}
	}
	noSlot := func() {
		t.Helper()
		if status().Current != nil {
			t.Fatal("unexpected received item")
		}
	}
	cooldown := func() { time.Sleep(550 * time.Millisecond) }
	certA, err := identity(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	certB, err := identity(b.dir)
	if err != nil {
		t.Fatal(err)
	}
	peerA, transA := (&daemon{cert: certA}).clipboardPeerClient(b.status.Fingerprint)
	defer transA.CloseIdleConnections()
	peerB, transB := (&daemon{cert: certB}).clipboardPeerClient(a.status.Fingerprint)
	defer transB.CloseIdleConnections()
	peerCall := func(client *http.Client, address, path string, body any, cap string) clipboardPendingReply {
		t.Helper()
		var wire []byte
		if body != nil {
			wire, _ = json.Marshal(body)
		}
		req, err := http.NewRequest(http.MethodPost, peerURL(address, path), strings.NewReader(string(wire)))
		if err != nil {
			t.Fatal(err)
		}
		if cap != "" {
			req.Header.Set(clipboardSourceCapHeader, cap)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var result clipboardPendingReply
		if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&result) != nil {
			t.Fatal("invalid peer reply")
		}
		return result
	}
	pending := func() string {
		t.Helper()
		q := peerCall(peerB, a.status.Address, peerClipboardPendingPath, nil, "")
		if q.State != "pending" || !validClipboardAutoPin(q.Generation) {
			t.Fatal("expected current pending offer")
		}
		return q.Generation
	}
	notice := func(gen, text string) clipboardPendingReply {
		t.Helper()
		m, err := clipboard.Describe("text", text)
		if err != nil {
			t.Fatal(err)
		}
		return peerCall(peerA, b.status.Address, peerClipboardSourceNoticePath, clipboardSourceNotice{Generation: gen, Metadata: m}, "")
	}
	if s := status(); s.Enabled || s.Current != nil {
		t.Fatal("recipient enabled by default")
	}
	if code, _ := callControl(&testDaemon{addr: b.addr}, http.MethodPost, clipboardSourceReceivePath, []byte(`{"action":"status"}`)); code != 403 {
		t.Fatal("inbox exposed without local control auth")
	}
	offer("prepare-deliver", "recipient not opted in", "not_confirmed")
	noSlot()
	pull(200, "recipient not opted in")
	cooldown()
	receive(map[string]string{"action": "enable", "peer": "A", "fingerprint": strings.Repeat("f", 64), "format": "text"}, 409)
	receive(map[string]string{"action": "enable", "peer": "A", "fingerprint": a.status.Fingerprint, "format": "html"}, 400)
	enable()
	if s := status(); !s.Enabled || s.Peer != "A" || s.Fingerprint != a.status.Fingerprint || s.Format != "text" {
		t.Fatal("wrong recipient consent")
	}
	// Existing explicit sources and legacy manual offers are never accepted by
	// automatic route, even with a forged metadata notice from that paired peer.
	offer("prepare", "ordinary app source", "")
	noSlot()
	gen := pending()
	if got := peerCall(peerB, a.status.Address, peerClipboardSourceAcceptPath, map[string]string{"generation": gen}, "65536"); got.State != "unknown" {
		t.Fatal("ordinary source eligible for auto accept")
	}
	if got := notice(gen, "ordinary app source"); got.State != "not_received" {
		t.Fatal("ordinary app source accepted by notice")
	}
	noSlot()
	pull(200, "ordinary app source")
	cooldown()
	post(t, a, "/v1/clipboard/offer", map[string]string{"peer": "B", "format": "text", "text": "manual clipboard"}, 200)
	gen = pending()
	if got := notice(gen, "manual clipboard"); got.State != "not_received" {
		t.Fatal("legacy manual offer auto accepted")
	}
	noSlot()
	pull(200, "manual clipboard")
	cooldown()
	// Even with history explicitly enabled, auto delivery uses only the
	// memory slot, not the disk-backed clipboard history or inbox/queue.
	post(t, b, "/v1/config", map[string]any{"clipboard": map[string]bool{"history_enabled": true}}, 200)
	const first = "first automatically received application text\nsecond line"
	offer("prepare-deliver", first, "received")
	slot := status().Current
	if slot == nil || !validClipboardAutoPin(slot.Generation) || slot.Size != len(first) || slot.text != "" {
		t.Fatal("missing metadata or local status leaked text")
	}
	if response := receive(map[string]string{"action": "status"}, 200); strings.Contains(string(response), `"text":`) || strings.Contains(string(response), first) {
		t.Fatal("status disclosed source payload")
	}
	read(slot.Generation, first, 200)
	pull(404, "")
	if got := notice(slot.Generation, first); got.State != "not_received" {
		t.Fatal("replayed notice accepted")
	}
	for _, p := range []string{"/v1/inbox", "/v1/queue"} {
		code, data := callControl(b, http.MethodGet, p, nil)
		if code != 200 || string(data) != "[]\n" && string(data) != "[]" {
			t.Fatal("auto source persisted ordinary inbox or queue")
		}
	}
	code, raw := callControl(b, http.MethodGet, clipboardHistoryPath, nil)
	var hist clipboardHistoryList
	if code != 200 || json.Unmarshal(raw, &hist) != nil || !hist.Enabled || len(hist.Entries) != 0 {
		t.Fatal("auto source persisted clipboard history")
	}
	cooldown()
	const second = "new application text"
	offer("prepare-deliver", second, "received")
	next := status().Current
	if next == nil || next.Generation == slot.Generation {
		t.Fatal("inbox did not advance exact generation")
	}
	read(slot.Generation, "", 409)
	receive(map[string]string{"action": "clear", "generation": slot.Generation}, 409)
	read(next.Generation, second, 200)
	receive(map[string]string{"action": "clear", "generation": next.Generation}, 200)
	noSlot()
	// Receiver pause clears consent and future event stays a manual offer.
	pause()
	if status().Enabled {
		t.Fatal("receiver pause not effective")
	}
	cooldown()
	offer("prepare-deliver", "paused receiver", "not_confirmed")
	noSlot()
	current := pending()
	enable()
	// Enabling never fetches an earlier offer by itself. A stale generation or
	// receiver cap cannot consume/replace the current live marked offer.
	noSlot()
	if got := peerCall(peerB, a.status.Address, peerClipboardSourceAcceptPath, map[string]string{"generation": current}, "1"); got.State != "unknown" {
		t.Fatal("receiver cap ignored")
	}
	if got := notice(strings.Repeat("e", 64), "paused receiver"); got.State != "not_received" {
		t.Fatal("stale generation auto accepted")
	}
	if pending() != current {
		t.Fatal("stale or oversized check consumed offer")
	}
	pull(200, "paused receiver")
	cooldown()
	// Sender policy pause invalidates delivery-authorized tickets.
	token := prepare("prepare-deliver")
	post(t, a, clipboardAutoPath, map[string]string{"action": "pause"}, 200)
	post(t, a, clipboardSourcePath, map[string]string{"action": "offer", "ticket": token, "text": "revoked sender consent"}, 409)
	noSlot()
	post(t, a, clipboardAutoPath, map[string]string{"action": "resume"}, 200)
	offer("prepare-deliver", "before recipient revocation", "received")
	post(t, b, "/v1/revoke", map[string]string{"name": "A", "fingerprint": a.status.Fingerprint}, 200)
	if s := status(); s.Enabled || s.Current != nil {
		t.Fatal("revocation retained automated receiving consent or bytes")
	}
}

func TestSourceDeliveryStrictNotice(t *testing.T) {
	good := `{"generation":"` + strings.Repeat("a", 64) + `","format":"text","size":3,"digest":"` + strings.Repeat("b", 64) + `"}`
	if _, ok := decodeClipboardSourceNotice([]byte(good)); !ok {
		t.Fatal("valid notice rejected")
	}
	for _, bad := range []string{strings.Replace(good, `"format":"text"`, `"format":"html"`, 1), strings.Replace(good, `"size":3`, `"size":65537`, 1), strings.Replace(good, `"size":3`, `"size":null`, 1), strings.TrimSuffix(good, "}") + `,"text":"not metadata"}`, strings.TrimSuffix(good, "}") + `,"size":2}`, good + ` {}`} {
		if _, ok := decodeClipboardSourceNotice([]byte(bad)); ok {
			t.Fatal("invalid notice accepted")
		}
	}
}

func TestSourceReceivePauseDuringAuthenticatedCallback(t *testing.T) {
	_, b := startDaemonPair(t)
	cert, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const text = "in flight app source fixture"
	metadata, err := clipboard.Describe("text", text)
	if err != nil {
		t.Fatal(err)
	}
	gen := strings.Repeat("a", 64)
	started, release := make(chan struct{}), make(chan struct{})
	var ready, done sync.Once
	unblock := func() { done.Do(func() { close(release) }) }
	defer unblock()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != peerClipboardSourceAcceptPath || r.Method != http.MethodPost || r.TLS == nil || r.Header.Get(clipboardSourceCapHeader) == "" {
			t.Error("unexpected callback route")
			w.WriteHeader(400)
			return
		}
		q, ok := decodeClipboardPendingGeneration(r.Body)
		if !ok || q != gen {
			t.Error("wrong callback generation")
			w.WriteHeader(400)
			return
		}
		ready.Do(func() { close(started) })
		<-release
		emit(w, clipboardAcceptedPendingReply{State: "accepted", Text: text, Metadata: metadata})
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAnyClientCert, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		if len(raw) != 1 || fingerprint(raw[0]) != b.status.Fingerprint {
			return errors.New("wrong receiving identity")
		}
		return validCert(raw)
	}}
	srv.StartTLS()
	defer srv.Close()
	defer unblock()
	p := Peer{Name: "fixture", Address: strings.TrimPrefix(srv.URL, "https://"), Fingerprint: fingerprint(cert.Certificate[0])}
	post(t, b, "/v1/peers", p, 200)
	post(t, b, clipboardSourceReceivePath, map[string]string{"action": "enable", "peer": p.Name, "fingerprint": p.Fingerprint, "format": "text"}, 200)
	client, tr := (&daemon{cert: cert}).clipboardPeerClient(b.status.Fingerprint)
	defer tr.CloseIdleConnections()
	response := make(chan string, 1)
	go func() {
		raw, _ := json.Marshal(clipboardSourceNotice{Generation: gen, Metadata: metadata})
		req, err := http.NewRequest(http.MethodPost, peerURL(b.status.Address, peerClipboardSourceNoticePath), bytes.NewReader(raw))
		if err != nil {
			response <- "request error"
			return
		}
		resp, err := client.Do(req)
		if err != nil {
			response <- "request error"
			return
		}
		defer resp.Body.Close()
		var q clipboardPendingReply
		if json.NewDecoder(resp.Body).Decode(&q) != nil {
			response <- "decode error"
			return
		}
		response <- q.State
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("authenticated source callback did not start")
	}
	// Explicit pause while callback is blocked. No lock is held across the
	// network transfer. The old callback cannot repopulate the new session.
	post(t, b, clipboardSourceReceivePath, map[string]string{"action": "pause", "peer": p.Name, "fingerprint": p.Fingerprint}, 200)
	post(t, b, clipboardSourceReceivePath, map[string]string{"action": "enable", "peer": p.Name, "fingerprint": p.Fingerprint, "format": "text"}, 200)
	unblock()
	select {
	case state := <-response:
		if state != "not_received" {
			t.Fatalf("stale callback returned %q", state)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("callback did not finish")
	}
	var status clipboardSourceReceiveStatus
	if json.Unmarshal(post(t, b, clipboardSourceReceivePath, map[string]string{"action": "status"}, 200), &status) != nil || !status.Enabled || status.Current != nil {
		t.Fatal("stale callback populated new receiver session")
	}
}
