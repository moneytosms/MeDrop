//go:build linux && !android

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type createResultRoundTrip func(*http.Request) (*http.Response, error)

func (f createResultRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSyncCreateResultLostReplyAndRestart(t *testing.T) {
	probeRoot, err := openGuardedCreateDir(canonicalTempDir(t))
	if err != nil {
		t.Skipf("requires anchored Linux directory: %v", err)
	}
	probeStage, err := stageGuardedCreate(probeRoot)
	if err != nil {
		probeRoot.Close()
		t.Skipf("requires O_TMPFILE: %v", err)
	}
	err = linkGuardedCreate(probeStage, probeRoot, "probe")
	probeStage.Close()
	probeRoot.Close()
	if err != nil {
		t.Skipf("requires anonymous link publication: %v", err)
	}

	sender, _ := startCreateResultTestDaemon(t, t.TempDir(), "A")
	receiver, stopReceiver := startCreateResultTestDaemon(t, t.TempDir(), "B")
	post(t, sender, "/v1/peers", receiver.status, http.StatusOK)
	post(t, receiver, "/v1/peers", sender.status, http.StatusOK)
	dst := canonicalTempDir(t)
	grant := addGrant(t, receiver, SyncGrant{Name: "result-grant", Peer: "A", Root: dst})
	cert, err := identity(sender.dir)
	if err != nil {
		t.Fatal(err)
	}
	newClient, transport := (&daemon{cert: cert}).clipboardPeerClient(receiver.status.Fingerprint)
	defer transport.CloseIdleConnections()
	req := func(method, route, body string) *http.Request {
		t.Helper()
		r, err := http.NewRequest(method, peerURL(receiver.status.Address, route), strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	call := func(r *http.Request, want int) (http.Header, []byte) {
		t.Helper()
		res, err := newClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(io.LimitReader(res.Body, 4096))
		if err != nil || res.StatusCode != want {
			t.Fatalf("status %d, want %d (%s) %v", res.StatusCode, want, body, err)
		}
		return res.Header, body
	}
	data := "approved bytes"
	prepare := func(name, optIn string) (string, string) {
		t.Helper()
		q := syncCreateSelection{Grant: grant.Name, Revision: grant.Revision, Name: name, Size: int64(len(data)), SHA256: fingerprint([]byte(data))}
		raw, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		r := req(http.MethodPost, peerSyncPrepareCreatePath, string(raw))
		if optIn != "" {
			r.Header.Set(syncCreateResultRequestHeader, optIn)
		}
		h, body := call(r, http.StatusOK)
		var offer syncCreateReceipt
		dec := json.NewDecoder(strings.NewReader(string(body)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&offer); err != nil || !validReceivingFingerprint(offer.Token) {
			t.Fatal("invalid or incompatible prepare body")
		}
		return offer.Token, h.Get(syncCreateResultIDHeader)
	}
	lookup := func(resultID, want string) {
		t.Helper()
		_, body := call(req(http.MethodPost, peerSyncCreateResultPath, fmt.Sprintf(`{"result_id":%q}`, resultID)), http.StatusOK)
		if strings.TrimSpace(string(body)) != fmt.Sprintf(`{"state":%q}`, want) {
			t.Fatalf("unexpected result: %s", body)
		}
	}
	_, legacyID := prepare("legacy.txt", "")
	if legacyID != "" {
		t.Fatal("legacy request unexpectedly negotiated a receipt ID")
	}
	token, id := prepare("reviewed.txt", "1")
	if !validSyncCreateResultID(id) || token == id {
		t.Fatal("missing independent result ID")
	}
	lookup(id, "unknown")
	_, neverApplied := prepare("not-sent.txt", "1")
	lookup(neverApplied, "unknown")
	// The actual TLS transport forwards the upload but never hands a response
	// to the caller. The client cannot learn success until a later lookup.
	dropReply := &http.Client{Transport: createResultRoundTrip(func(r *http.Request) (*http.Response, error) {
		res, err := transport.RoundTrip(r)
		if err != nil {
			return nil, err
		}
		_ = res.Body.Close()
		return nil, io.ErrUnexpectedEOF
	})}
	r := req(http.MethodPut, peerSyncApplyCreatePath, data)
	r.Header.Set(syncCreateTokenHeader, token)
	if _, err := dropReply.Do(r); err == nil {
		t.Fatal("caller falsely received a response")
	}
	stopReceiver() // Wait for Run's deferred SQLite close and state unlock.
	receiver, _ = startCreateResultTestDaemon(t, receiver.dir, "B")
	lookup(id, "confirmed_created")
	lookup(neverApplied, "unknown")
	r = req(http.MethodPut, peerSyncApplyCreatePath, data)
	r.Header.Set(syncCreateTokenHeader, token)
	call(r, http.StatusConflict)
	path := filepath.Join(dst, "reviewed.txt")
	if got, err := os.ReadFile(path); err != nil || string(got) != data {
		t.Fatalf("wrong received contents: %q (%v)", got, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	lookup(id, "confirmed_created") // historical outcome only, not current presence
	addGrant(t, receiver, SyncGrant{Name: grant.Name, Peer: grant.Peer, Root: canonicalTempDir(t)})
	lookup(id, "unknown") // an old revision cannot disclose stored results
}

// Unlike waiting for a control file to disappear, Run returning also proves
// that the daemon has released its state lock before a restart.
func startCreateResultTestDaemon(t *testing.T, dir, name string) (*testDaemon, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var stoppedErr error
	go func() {
		defer close(done)
		stoppedErr = Run(ctx, dir, "127.0.0.1:0", name)
	}()
	var stopped bool
	stop := func() {
		t.Helper()
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case <-done:
			if stoppedErr != nil {
				t.Errorf("daemon failed: %v", stoppedErr)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("daemon did not stop")
		}
	}
	t.Cleanup(stop)
	until := time.After(6 * time.Second)
	ticks := time.NewTicker(10 * time.Millisecond)
	defer ticks.Stop()
	for {
		addr, errA := os.ReadFile(filepath.Join(dir, "control.addr"))
		access, errB := os.ReadFile(filepath.Join(dir, "control.token"))
		if errA == nil && errB == nil {
			d := &testDaemon{dir: dir, addr: string(addr), token: string(access)}
			d.status = getStatus(t, d)
			return d, stop
		}
		select {
		case <-done:
			t.Fatalf("daemon exited before control was ready: %v", stoppedErr)
		case <-until:
			t.Fatal("daemon did not publish control state")
		case <-ticks.C:
		}
	}
}
