package core

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func startBlockFixture(t *testing.T, dir, name string) (*testDaemon, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, dir, "127.0.0.1:0", name) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("daemon stop: %v", err)
				}
			case <-time.After(8 * time.Second):
				t.Error("daemon stop timeout")
			}
		})
	}
	t.Cleanup(stop)
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		addr, ae := os.ReadFile(filepath.Join(dir, "control.addr"))
		token, te := os.ReadFile(filepath.Join(dir, "control.token"))
		if ae == nil && te == nil {
			d := &testDaemon{dir: dir, addr: string(addr), token: string(token)}
			d.status = getStatus(t, d)
			return d, stop
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("daemon did not start")
	return nil, stop
}

func blockedGet[T any](t *testing.T, d *testDaemon, path string) T {
	t.Helper()
	code, raw := callControl(d, "GET", path, nil)
	var out T
	if code != 200 || json.Unmarshal(raw, &out) != nil {
		t.Fatalf("get %s: %d %s", path, code, raw)
	}
	return out
}

func TestBlockedPeerPairedRestartAndUnblock(t *testing.T) {
	aDir, bDir := t.TempDir(), t.TempDir()
	a, stopA := startBlockFixture(t, aDir, "A")
	b, _ := startBlockFixture(t, bDir, "B")
	post(t, a, "/v1/peers", b.status, 200)
	post(t, b, "/v1/peers", a.status, 200)
	other := Peer{Name: "Other", Address: "127.0.0.1:1", Fingerprint: strings.Repeat("a", 64)}
	post(t, a, "/v1/peers", other, 200)

	// Receive genuine data before block; retained thereafter.
	post(t, b, "/v1/send", Job{Peer: "A", Text: "retained before block", Kind: "text"}, 202)
	var before Item
	for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); {
		items := blockedGet[[]Item](t, a, "/v1/inbox")
		if len(items) > 0 {
			before = items[0]
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if before.TransferKey == "" {
		t.Fatal("did not receive initial text")
	}
	// Set a trusted but unresponsive outbound address to leave queue waiting.
	hold, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	offline := b.status
	offline.Address = hold.Addr().String()
	post(t, a, "/v1/peers", offline, 200)
	var job Job
	if err = json.Unmarshal(post(t, a, "/v1/send", Job{Peer: "B", Text: "retain queued", Kind: "text"}, 202), &job); err != nil {
		t.Fatal(err)
	}
	root := canonicalTempDir(t)
	addGrant(t, a, SyncGrant{Name: "inbound", Peer: "B", Root: root})
	var watch SyncWatch
	if json.Unmarshal(post(t, a, "/v1/sync/watches", map[string]any{"action": "add", "peer": "B", "grant": "outbound", "source": root, "interval_seconds": 60}, 200), &watch) != nil {
		t.Fatal("watch create")
	}
	post(t, a, "/v1/peer-book", map[string]string{"action": "favorite", "peer": "B"}, 200)
	post(t, a, "/v1/peers/block", map[string]string{"name": "B", "fingerprint": other.Fingerprint}, 409)
	post(t, a, "/v1/peers/block", map[string]string{"name": "B"}, 400)
	if len(blockedGet[[]Peer](t, a, "/v1/peers")) != 2 {
		t.Fatal("stale block changed trust")
	}
	var record BlockedPeer
	if json.Unmarshal(post(t, a, "/v1/peers/block", map[string]string{"name": "B", "fingerprint": b.status.Fingerprint}, 200), &record) != nil || record.Fingerprint != b.status.Fingerprint || !validSyncDigest(record.Revision) {
		t.Fatal("block receipt")
	}

	checkHeld := func(a *testDaemon) {
		t.Helper()
		peers := blockedGet[[]Peer](t, a, "/v1/peers")
		if len(peers) != 1 || peers[0].Name != "Other" {
			t.Fatalf("trusted rows changed: %+v", peers)
		}
		rows := blockedGet[[]BlockedPeer](t, a, "/v1/peers/blocked")
		if len(rows) != 1 || rows[0].Fingerprint != record.Fingerprint || rows[0].Revision != record.Revision {
			t.Fatalf("blocked rows changed: %+v", rows)
		}
		if jobs := blockedGet[[]Job](t, a, "/v1/queue"); len(jobs) != 1 || jobs[0].ID != job.ID || jobs[0].Status != "paused" {
			t.Fatalf("queued work changed %+v", jobs)
		}
		if watches := blockedGet[[]SyncWatch](t, a, "/v1/sync/watches"); len(watches) != 1 || watches[0].ID != watch.ID || !watches[0].Paused {
			t.Fatalf("watches changed %+v", watches)
		}
		if rows := blockedGet[[]Item](t, a, "/v1/inbox"); len(rows) != 1 || rows[0].TransferKey != before.TransferKey {
			t.Fatalf("inbox changed %+v", rows)
		}
		saved, readErr := os.ReadFile(filepath.Join(a.dir, before.Path))
		if readErr != nil || string(saved) != "retained before block" {
			t.Fatal("inbox bytes changed")
		}
		for _, f := range job.Files {
			mustExist(t, f.Path)
		}
		if grants := blockedGet[[]SyncGrant](t, a, "/v1/sync/grants"); len(grants) != 0 {
			t.Fatal("grant not revoked")
		}
		if book := blockedGet[peerBookView](t, a, "/v1/peer-book"); len(book.Favorites) != 0 {
			t.Fatal("favorite not revoked")
		}
		post(t, a, "/v1/queue", map[string]string{"id": job.ID, "action": "resume"}, 409)
		post(t, a, "/v1/sync/watches", map[string]string{"id": watch.ID, "action": "resume"}, 409)
		alias := b.status
		alias.Name = "New alias"
		post(t, a, "/v1/peers", alias, 409)
		post(t, a, "/v1/peers", b.status, 409)
		// Actual blocked certificate is rejected at the normal peer TLS layer.
		cert, err := identity(bDir)
		if err != nil {
			t.Fatal(err)
		}
		remote := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, InsecureSkipVerify: true}, DisableKeepAlives: true}
		defer remote.CloseIdleConnections()
		if resp, err := (&http.Client{Transport: remote, Timeout: 2 * time.Second}).Get("https://" + a.status.Address + "/peer/v1/clipboard/pull"); err == nil {
			resp.Body.Close()
			t.Fatal("blocked certificate reached peer handler")
		}
	}
	checkHeld(a)
	stopA()
	a, _ = startBlockFixture(t, aDir, "A")
	checkHeld(a)
	post(t, a, "/v1/peers/unblock", map[string]string{"fingerprint": record.Fingerprint, "revision": strings.Repeat("b", 64)}, 409)
	post(t, a, "/v1/peers/unblock", map[string]string{"fingerprint": record.Fingerprint, "revision": record.Revision}, 200)
	if rows := blockedGet[[]BlockedPeer](t, a, "/v1/peers/blocked"); len(rows) != 0 {
		t.Fatal("unblock did not remove exact record")
	}
	if peers := blockedGet[[]Peer](t, a, "/v1/peers"); len(peers) != 1 {
		t.Fatal("unblock conferred trust")
	}
	post(t, a, "/v1/peers", b.status, 200)
	if jobs := blockedGet[[]Job](t, a, "/v1/queue"); len(jobs) != 1 || jobs[0].Status != "paused" {
		t.Fatal("re-pair resumed job")
	}
	if watches := blockedGet[[]SyncWatch](t, a, "/v1/sync/watches"); len(watches) != 1 || !watches[0].Paused {
		t.Fatal("re-pair resumed watch")
	}
	var again BlockedPeer
	_ = json.Unmarshal(post(t, a, "/v1/peers/block", map[string]string{"name": "B", "fingerprint": b.status.Fingerprint}, 200), &again)
	if again.Revision == record.Revision {
		t.Fatal("block revision reused")
	}
	post(t, a, "/v1/peers/unblock", map[string]string{"fingerprint": record.Fingerprint, "revision": record.Revision}, 409)
}

func TestBlockedPeerMigrationAndRollback(t *testing.T) {
	dir := t.TempDir()
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	pin := strings.Repeat("a", 64)
	p := Peer{Name: "A", Fingerprint: pin, Address: "127.0.0.1:1"}
	db0 := db{Peers: map[string]Peer{"A": p}, Queue: []Job{{ID: "job", Peer: "A", TargetFingerprint: pin, Status: "queued"}}, Watches: map[string]SyncWatch{"watch": {ID: "watch", Peer: "A", Fingerprint: pin}}}
	if err = st.save(db0); err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec("DROP TABLE blocked_peers"); err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec("PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := st.load()
	if err != nil || len(data.Peers) != 1 || len(data.Queue) != 1 || len(data.Watches) != 1 || len(data.BlockedPeers) != 0 {
		t.Fatalf("v1 migration %+v %v", data, err)
	}
	var version int
	if err = st.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 2 {
		t.Fatal("migration failed to mark newer schema")
	}
	d := &daemon{dir: dir, store: st, data: data}
	st.Close() // force atomic save failure and verify in-memory transaction rollback
	req := httptest.NewRequest(http.MethodPost, "/v1/peers/block", strings.NewReader(fmt.Sprintf(`{"name":"A","fingerprint":"%s"}`, pin)))
	w := httptest.NewRecorder()
	d.control(w, req, Peer{})
	if w.Code != 500 || d.data.Peers["A"].Fingerprint != pin || len(d.data.BlockedPeers) != 0 || d.data.Queue[0].Status != "queued" || d.data.Watches["watch"].Paused {
		t.Fatalf("rollback failed: %d %+v", w.Code, d.data)
	}
	delete(d.data.Peers, "A")
	b := BlockedPeer{Name: "A", Fingerprint: pin, Revision: strings.Repeat("b", 64), BlockedAt: time.Now()}
	d.data.BlockedPeers[pin] = b
	w = httptest.NewRecorder()
	d.control(w, httptest.NewRequest(http.MethodPost, "/v1/peers/unblock", strings.NewReader(fmt.Sprintf(`{"fingerprint":"%s","revision":"%s"}`, pin, b.Revision))), Peer{})
	if w.Code != 500 || d.data.BlockedPeers[pin].Revision != b.Revision {
		t.Fatal("failed unblock removed tombstone")
	}
}

func TestBlockedPeerClearsNetworkRetryAndRollbackRestores(t *testing.T) {
	p := Peer{Name: "A", Fingerprint: strings.Repeat("a", 64)}
	d := &daemon{data: db{Peers: map[string]Peer{"A": p}, Queue: []Job{{ID: "job", Peer: "A", TargetFingerprint: p.Fingerprint, Status: "queued", networkRetryEligible: true}}}}
	record, old := d.blockPeerLocked(p)
	if d.data.Queue[0].Status != "paused" || d.data.Queue[0].networkRetryEligible {
		t.Fatal("blocked job remained retry eligible")
	}
	d.rollbackBlockLocked(record, old)
	if d.data.Queue[0].Status != "queued" || !d.data.Queue[0].networkRetryEligible {
		t.Fatal("failed block did not restore exact retry eligibility")
	}
}

// The handshake refuses a blocked device, but it may have a connection open.
func TestBlockedOnAnOpenConnectionCannotAskAgain(t *testing.T) {
	a, b := startAlone(t, "A", "127.0.0.1:0"), startAlone(t, "B", "127.0.0.1:0")
	va, vb := startPair(t, a, b)
	post(t, a, "/v1/pair/nearby/confirm", map[string]string{"id": va.ID, "mode": "manual"}, 200)
	post(t, b, "/v1/pair/nearby/confirm", map[string]string{"id": vb.ID, "mode": "manual"}, 200)
	waitFor(t, "trust", func() bool { return len(controlJSON[[]Peer](t, a, "/v1/peers")) == 1 })
	cert, err := identity(b.dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, InsecureSkipVerify: true}}
	defer tr.CloseIdleConnections()
	ask := func() int {
		res, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Post(peerURL(a.status.Address, pairPathPrefix+"start"),
			"application/json", strings.NewReader(`{"name":"x","commit":"`+strings.Repeat("0", 64)+`"}`))
		if err != nil {
			return 0
		}
		defer res.Body.Close()
		_, _ = io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	if got := ask(); got != 200 {
		t.Fatalf("before: %d", got)
	}
	post(t, a, "/v1/peers/block", map[string]string{"name": "B", "fingerprint": b.status.Fingerprint}, 200)
	if got := ask(); got != 403 {
		t.Fatalf("a blocked device may ask to pair: %d", got)
	}
}
