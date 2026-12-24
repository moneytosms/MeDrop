package core

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
	if va.Code != vb.Code || len(va.Code) != 6 || va.Incoming || !vb.Incoming || va.Name != "Bs Mac" || vb.Name != "A" {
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
	post(t, a, "/v1/send", map[string]any{"peer": "Bs Mac", "kind": "text", "text": "hi"}, 202)
	waitFor(t, "a request on B", func() bool { return len(controlJSON[homeView](t, b, "/v1/home").Incoming) == 1 })
	post(t, b, "/v1/send", map[string]any{"peer": "A", "kind": "text", "text": "hello"}, 202)
	waitFor(t, "delivery to A", func() bool { return len(controlJSON[homeView](t, a, "/v1/home").Received) == 1 })
	waitFor(t, "presence", func() bool { return controlJSON[homeView](t, b, "/v1/home").People[0].Presence == "ready" })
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
	for _, path := range []string{"/", peerReachabilityPath, peerDeviceInfoPath, "/peer/v1/sync", "/peer/v1/clipboard/pull", "/peer/v1/" + strings.Repeat("a", 64) + "-0", "/peer/v1/pair", "/peer/v1/pair/../sync"} {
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
