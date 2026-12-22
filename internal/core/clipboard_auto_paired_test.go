package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/clipboard"
)

// This harness injects a synthetic source into the policy session. It does not
// install a watcher or read from any native clipboard.
func TestClipboardAutoSessionWithPairedPull(t *testing.T) {
	other, selected := startDaemonPair(t)
	dir := t.TempDir()
	cert, err := identity(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{dir: dir, cert: cert}
	t.Cleanup(func() {
		d.mu.Lock()
		d.clearClipboardOffer()
		d.mu.Unlock()
		if d.store != nil {
			_ = d.store.Close()
		}
	})
	d.data.Peers = map[string]Peer{"A": other.status, "B": selected.status}
	d.data.Config.Clipboard = ClipboardSettings{AutoTargetPeer: "B", AutoTargetFingerprint: selected.status.Fingerprint, MaxPayloadBytes: 1024}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/peer/v1/clipboard/pull" {
			http.NotFound(w, r)
			return
		}
		d.receiveClipboard(w, r)
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAnyClientCert,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if err := validCert(raw); err != nil {
				return err
			}
			if _, ok := d.peerByFingerprint(fingerprint(raw[0])); !ok {
				return errors.New("unpaired synthetic test peer")
			}
			return nil
		}}
	srv.StartTLS()
	defer srv.Close()
	p := Peer{Name: "synthetic-source", Address: strings.TrimPrefix(srv.URL, "https://"), Fingerprint: fingerprint(cert.Certificate[0])}
	for _, peer := range []*testDaemon{other, selected} {
		post(t, peer, "/v1/peers", p, 200)
	}
	pull := func(peer *testDaemon) (int, []byte) {
		return callControl(peer, http.MethodPost, "/v1/clipboard/pull", []byte(`{"peer":"synthetic-source"}`))
	}
	update := func(fn func(*ClipboardSettings)) {
		d.mu.Lock()
		defer d.mu.Unlock()
		before := d.data.Config.Clipboard
		fn(&d.data.Config.Clipboard)
		d.invalidateClipboardAutoLocked(before)
	}
	const payload = "synthetic known-origin clipboard text"
	run := func(g *clipboard.AutoGate, count int, sample func(int) string, change func(), wantProbes, wantReads, wantPublished int) {
		t.Helper()
		ticks := make(chan time.Time, count)
		now := time.Now()
		for i := 0; i < count; i++ {
			ticks <- now.Add(time.Duration(i) * time.Second)
		}
		close(ticks)
		probes, reads, published := 0, 0, 0
		session := clipboard.AutoSession{Snapshot: d.clipboardAutoSnapshot, Gate: g,
			Probe: func(context.Context) (clipboard.AutoObservation, error) {
				probes++
				return clipboard.AutoObservation{Revision: uint64(probes), OriginKnown: true, SourceApp: "test fixture"}, nil
			},
			Read: func(_ context.Context, observation clipboard.AutoObservation, maxBytes int) (string, error) {
				reads++
				if maxBytes != 1024 {
					t.Fatalf("unexpected synthetic source cap %d", maxBytes)
				}
				text := sample(int(observation.Revision))
				if observation.Revision == 2 && change != nil {
					change()
				}
				return text, nil
			},
			Publish: func(ctx context.Context, target clipboard.AutoTarget, gen uint64, text string) error {
				err := d.publishClipboardAuto(ctx, target, gen, text)
				if err == nil {
					published++
				}
				return err
			},
		}
		if err := session.Run(t.Context(), ticks); err != nil || probes != wantProbes || reads != wantReads || published != wantPublished {
			t.Fatalf("composed session: probes=%d reads=%d publications=%d err=%v", probes, reads, published, err)
		}
	}
	baseline := func(i int) string {
		if i == 1 {
			return "synthetic baseline"
		}
		return payload
	}
	absent := func(peer *testDaemon) {
		t.Helper()
		if code, _ := pull(peer); code != http.StatusNotFound {
			t.Fatalf("unexpected offer status %d", code)
		}
	}
	run(&clipboard.AutoGate{}, 2, baseline, nil, 0, 0, 0)
	update(func(c *ClipboardSettings) { c.AutoSync = true })
	run(&clipboard.AutoGate{}, 2, baseline, func() { update(func(c *ClipboardSettings) { c.Paused = true }) }, 2, 1, 0)
	absent(selected)
	run(&clipboard.AutoGate{}, 2, baseline, nil, 0, 0, 0)
	update(func(c *ClipboardSettings) { c.Paused = false })
	run(&clipboard.AutoGate{}, 2, baseline, func() { update(func(c *ClipboardSettings) { c.AutoTargetFingerprint = strings.Repeat("a", 64) }) }, 2, 1, 0)
	absent(selected)
	update(func(c *ClipboardSettings) { c.AutoTargetFingerprint = selected.status.Fingerprint })
	run(&clipboard.AutoGate{}, 2, baseline, func() {
		// Model a committed revocation while the synthetic adapter is reading.
		// Production revoke persistence is covered separately; putting SQLite
		// inside the source's fixed deadline makes this assertion I/O-dependent.
		d.mu.Lock()
		defer d.mu.Unlock()
		before := d.data.Config.Clipboard
		delete(d.data.Peers, "B")
		d.data.Config.Clipboard.AutoTargetPeer = ""
		d.data.Config.Clipboard.AutoTargetFingerprint = ""
		d.data.Config.Clipboard.Paused = true
		d.invalidateClipboardAutoLocked(before)
	}, 2, 1, 0)
	if code, _ := pull(selected); code != http.StatusBadGateway {
		t.Fatalf("revoked receiver unexpectedly reached peer: %d", code)
	}
	d.mu.Lock()
	d.data.Peers["B"] = selected.status
	d.mu.Unlock()
	update(func(c *ClipboardSettings) {
		c.AutoTargetPeer = "B"
		c.AutoTargetFingerprint = selected.status.Fingerprint
		c.Paused = false
	})
	run(&clipboard.AutoGate{}, 3, baseline, nil, 3, 2, 1)
	absent(other)
	code, body := pull(selected)
	var got clipboardReply
	if code != http.StatusOK || json.Unmarshal(body, &got) != nil || got.Text != payload {
		t.Fatalf("selected receiver did not get the exact fixture: status %d", code)
	}
	absent(selected)
	// Feed only the exact literal from the successful authenticated pull into
	// the test's remote observation. No system clipboard apply or capture.
	echo := &clipboard.AutoGate{}
	echo.ObserveRemote(time.Now(), got.Text)
	run(echo, 2, baseline, nil, 2, 1, 0)
	absent(selected)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.clipboardOffer != nil || len(d.data.Queue) != 0 {
		t.Fatal("unexpected residual offer or transfer queue")
	}
}
