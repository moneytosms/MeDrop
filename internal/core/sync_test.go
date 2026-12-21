package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSyncRejectsStalePlanAndUnverifiedBody(t *testing.T) {
	rootDir := t.TempDir()
	canon, e := filepath.EvalSymlinks(rootDir)
	if e != nil {
		t.Fatal(e)
	}
	cert := []byte("test local peer")
	pin := fingerprint(cert)
	dest := filepath.Join(canon, "document")
	if e = os.WriteFile(dest, []byte("current"), 0600); e != nil {
		t.Fatal(e)
	}
	d := daemon{inbound: make(chan struct{}, 1), data: db{Peers: map[string]Peer{"source": {Fingerprint: pin}}, Grants: map[string]SyncGrant{"docs": {Name: "docs", Peer: "source", Root: canon, Fingerprint: pin, Revision: "v1"}}}}
	send := func(old, body, claim string, status int) {
		t.Helper()
		r := httptest.NewRequest("PUT", "https://local/peer/v1/sync", strings.NewReader(body))
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
		r.Header.Set("X-Sync-Grant", "docs")
		r.Header.Set("X-Sync-Path", hex.EncodeToString([]byte("document")))
		r.Header.Set("X-Sync-Expected", fingerprint([]byte(old)))
		r.Header.Set("X-Sync-SHA256", fingerprint([]byte(claim)))
		r.Header.Set("X-Sync-Revision", "v1")
		w := httptest.NewRecorder()
		d.receiveSync(w, r)
		if w.Code != status {
			t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body)
		}
		b, e := os.ReadFile(dest)
		if e != nil || string(b) != "current" {
			t.Fatalf("destination changed: %q %v", b, e)
		}
		entries, e := os.ReadDir(canon)
		if e != nil || len(entries) != 1 {
			t.Fatalf("staging leaked: %v %v", entries, e)
		}
	}
	send("earlier", "differ", "differ", 409)
	send("current", "differ", "expected", 422)
}
func TestOptInWatchBackoffAfterPeerRevocation(t *testing.T) {
	d := daemon{dir: t.TempDir(), data: db{Watches: map[string]SyncWatch{"x": {ID: "x", Peer: "revoked", Grant: "valid", Fingerprint: "pinned", Interval: 60}}}}
	cleanupFixtureStore(t, &d)
	before := time.Now()
	d.watchStep(context.Background(), before)
	w := d.data.Watches["x"]
	if w.Failures != 1 || w.LastError == "" || w.Next.Before(before.Add(120*time.Second)) {
		t.Fatalf("watch did not back off: %+v", w)
	}
}
