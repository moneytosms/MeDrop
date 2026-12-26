package core

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func peerPOST(t *testing.T, from *testDaemon, target Peer, path, body string) (int, []byte) {
	t.Helper()
	cert, err := identity(from.dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion:         tls.VersionTLS13,
		Certificates:       []tls.Certificate{cert},
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if err := validCert(raw); err != nil {
				return err
			}
			if fingerprint(raw[0]) != target.Fingerprint {
				return fmt.Errorf("pin mismatch")
			}
			return nil
		},
	}}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequest(http.MethodPost, peerURL(target.Address, path), strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out json.RawMessage
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestSyncAskRoundTripAndRealSync(t *testing.T) {
	a, b := startDaemonPair(t)
	srcDir := canonicalTempDir(t)
	dstDir := canonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(srcDir, "hello.txt"), []byte("synced via ask"), 0600); err != nil {
		t.Fatal(err)
	}

	// Capture revision before ask arrives.
	beforeBg := controlJSON[homeView](t, b, "/v1/home?background=1")
	if len(beforeBg.SyncAsks) != 0 {
		t.Fatalf("expected empty sync_asks, got %+v", beforeBg.SyncAsks)
	}

	// A asks B for "docs". Nothing is granted automatically (even though A is "mine").
	code, raw := callControl(a, http.MethodPost, localSyncAskPath, []byte(fmt.Sprintf(`{"peer":"B","fingerprint":%q,"name":"docs"}`, b.status.Fingerprint)))
	if code != 200 || !strings.Contains(string(raw), `"state":"waiting"`) {
		t.Fatalf("ask status=%d body=%s", code, raw)
	}
	if grants := controlJSON[[]SyncGrant](t, b, "/v1/sync/grants"); len(grants) != 0 {
		t.Fatalf("grant created without local answer: %+v", grants)
	}

	// Appears on B's home even in background=1 mode and changes revision.
	afterBg := controlJSON[homeView](t, b, "/v1/home?background=1")
	if len(afterBg.SyncAsks) != 1 || afterBg.SyncAsks[0].Name != "docs" || afterBg.SyncAsks[0].Fingerprint != a.status.Fingerprint {
		t.Fatalf("unexpected sync_asks: %+v", afterBg.SyncAsks)
	}
	if afterBg.Revision == beforeBg.Revision {
		t.Fatal("sync ask did not change home revision")
	}
	askID := afterBg.SyncAsks[0].ID

	// Bad root (relative, symlink, state folder) returns error and KEEPS the ask.
	linkPath := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dstDir, linkPath); err != nil {
		t.Fatal(err)
	}
	for _, badRoot := range []string{"relative/path", linkPath, b.dir} {
		code, _ = callControl(b, http.MethodPost, localSyncAnswerPath, []byte(fmt.Sprintf(`{"id":%q,"accept":true,"root":%q}`, askID, badRoot)))
		if code != http.StatusBadRequest {
			t.Fatalf("bad root %q returned %d", badRoot, code)
		}
		if len(controlJSON[homeView](t, b, "/v1/home?background=1").SyncAsks) != 1 {
			t.Fatalf("ask lost after bad root %q", badRoot)
		}
	}

	// Accept with valid destination root; path never appears in response.
	code, raw = callControl(b, http.MethodPost, localSyncAnswerPath, []byte(fmt.Sprintf(`{"id":%q,"accept":true,"root":%q}`, askID, dstDir)))
	if code != 200 || strings.Contains(string(raw), dstDir) || !strings.Contains(string(raw), `"state":"allowed"`) {
		t.Fatalf("accept status=%d body=%s", code, raw)
	}
	if len(controlJSON[homeView](t, b, "/v1/home?background=1").SyncAsks) != 0 {
		t.Fatal("ask still present after accept")
	}

	// Wait past the 1/sec rate limit and poll again -> allowed.
	time.Sleep(1100 * time.Millisecond)
	code, raw = callControl(a, http.MethodPost, localSyncAskPath, []byte(fmt.Sprintf(`{"peer":"B","fingerprint":%q,"name":"docs"}`, b.status.Fingerprint)))
	if code != 200 || !strings.Contains(string(raw), `"state":"allowed"`) {
		t.Fatalf("post-accept ask status=%d body=%s", code, raw)
	}

	// Run a real sync using the newly created grant.
	code, raw = callControl(a, http.MethodPost, "/v1/sync", []byte(fmt.Sprintf(`{"peer":"B","grant":"docs","source":%q,"dry_run":false}`, srcDir)))
	if code != 200 {
		t.Fatalf("real sync failed: %d %s", code, raw)
	}
	got, err := os.ReadFile(filepath.Join(dstDir, "hello.txt"))
	if err != nil || string(got) != "synced via ask" {
		t.Fatalf("synced file = %q err=%v", got, err)
	}
}

func TestSyncAskSecurityDeclineExpiryAndValidation(t *testing.T) {
	a, b := startDaemonPair(t)
	stranger := startAlone(t, "Stranger", "127.0.0.1:0")

	// Unknown peer refused.
	if code, _ := peerPOST(t, stranger, b.status, peerSyncAskPath, `{"name":"docs"}`); code != http.StatusForbidden {
		t.Fatalf("unknown peer ask status = %d, want 403", code)
	}

	// Bad names rejected with 400.
	for _, bad := range []string{"", "../x", "-lead", "has space", strings.Repeat("a", 49)} {
		code, _ := callControl(a, http.MethodPost, localSyncAskPath, []byte(fmt.Sprintf(`{"peer":"B","fingerprint":%q,"name":%q}`, b.status.Fingerprint, bad)))
		if code != http.StatusBadRequest {
			t.Fatalf("bad name %q returned %d", bad, code)
		}
	}

	// Wrong certificate / fingerprint mismatch refused.
	code, _ := callControl(a, http.MethodPost, localSyncAskPath, []byte(fmt.Sprintf(`{"peer":"B","fingerprint":%q,"name":"docs"}`, stranger.status.Fingerprint)))
	if code != http.StatusConflict {
		t.Fatalf("wrong fingerprint status = %d, want 409", code)
	}

	// Decline is remembered without asking the user again.
	code, raw := callControl(a, http.MethodPost, localSyncAskPath, []byte(fmt.Sprintf(`{"peer":"B","fingerprint":%q,"name":"photos"}`, b.status.Fingerprint)))
	if code != 200 || !strings.Contains(string(raw), `"state":"waiting"`) {
		t.Fatalf("initial ask = %d %s", code, raw)
	}
	askID := controlJSON[homeView](t, b, "/v1/home?background=1").SyncAsks[0].ID
	code, raw = callControl(b, http.MethodPost, localSyncAnswerPath, []byte(fmt.Sprintf(`{"id":%q,"accept":false}`, askID)))
	if code != 200 || !strings.Contains(string(raw), `"state":"declined"`) {
		t.Fatalf("decline = %d %s", code, raw)
	}
	time.Sleep(1100 * time.Millisecond)
	code, raw = callControl(a, http.MethodPost, localSyncAskPath, []byte(fmt.Sprintf(`{"peer":"B","fingerprint":%q,"name":"photos"}`, b.status.Fingerprint)))
	if code != 200 || !strings.Contains(string(raw), `"state":"declined"`) {
		t.Fatalf("repeated ask after decline = %d %s", code, raw)
	}
	if len(controlJSON[homeView](t, b, "/v1/home?background=1").SyncAsks) != 0 {
		t.Fatal("declined ask re-appeared on home")
	}

	// Rate limit (1/sec per peer).
	if code, _ := callControl(a, http.MethodPost, localSyncAskPath, []byte(fmt.Sprintf(`{"peer":"B","fingerprint":%q,"name":"photos"}`, b.status.Fingerprint))); code != http.StatusTooManyRequests {
		t.Fatalf("rate limit status = %d, want 429", code)
	}

	// Away peer returns {"state":"away"}.
	dead := Peer{Name: "Dead", Address: "127.0.0.1:1", Fingerprint: strings.Repeat("c", 64)}
	post(t, a, "/v1/peers", dead, 200)
	code, raw = callControl(a, http.MethodPost, localSyncAskPath, []byte(fmt.Sprintf(`{"peer":"Dead","fingerprint":%q,"name":"docs"}`, dead.Fingerprint)))
	if code != 200 || !strings.Contains(string(raw), `"state":"away"`) {
		t.Fatalf("away peer = %d %s", code, raw)
	}

	// Expiry removes asks older than syncAskTTL (2 minutes after last poll).
	d := &daemon{cert: mustTestCert(t)}
	old := time.Now().Add(-syncAskTTL - time.Second)
	d.syncAsks.pending = map[string]*syncAsk{
		"pin": {id: strings.Repeat("d", 64), fingerprint: "pin", name: "docs", lastPoll: old},
	}
	if got := d.syncAsks.snapshot(time.Now()); len(got) != 0 {
		t.Fatalf("expired ask not dropped: %+v", got)
	}
}
