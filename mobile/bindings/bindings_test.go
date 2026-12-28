package bindings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/paircard"
)

func TestSharedDaemon(t *testing.T) {
	s := Start(t.TempDir(), "127.0.0.1:0", "mobile-test")
	defer s.Stop()
	if status := awaitStatus(t, s); status["name"] != "mobile-test" || len(status["fingerprint"]) != 64 {
		t.Fatalf("unexpected shared daemon status: %v", status)
	}
	if _, err := s.Call("POST", "unknown", "{}"); err == nil {
		t.Fatal("allowed unsupported operation")
	}
	if data, err := s.Call("GET", "peers", ""); err != nil || data != "[]\n" {
		t.Fatalf("unexpected peers: %q (%v)", data, err)
	}
}

func awaitStatus(t *testing.T, session *Session) map[string]string {
	t.Helper()
	// Windows hosted runners can be heavily loaded during SQLite/keychain startup.
	// Wait for readiness within a finite budget, but report an actual daemon
	// exit immediately instead of mistaking it for slow startup.
	deadline := time.Now().Add(15 * time.Second)
	for {
		select {
		case <-session.done:
			t.Fatalf("daemon exited before readiness: %v", session.err)
		default:
		}
		data, err := session.Call("GET", "status", "")
		if err == nil {
			var status map[string]string
			if json.Unmarshal([]byte(data), &status) == nil {
				return status
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon unavailable: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMobileBridgeTextTransfer(t *testing.T) {
	a := Start(t.TempDir(), "127.0.0.1:0", "alpha")
	defer a.Stop()
	dest := t.TempDir()
	b := Start(dest, "127.0.0.1:0", "beta")
	defer b.Stop()
	sa, sb := awaitStatus(t, a), awaitStatus(t, b)
	pair := func(session *Session, status map[string]string) {
		t.Helper()
		payload, _ := json.Marshal(status)
		if _, err := session.Call("POST", "peers", string(payload)); err != nil {
			t.Fatal(err)
		}
	}
	pair(a, sb)
	pair(b, sa)
	if _, err := a.Call("POST", "send", `{"peer":"beta","kind":"text","text":"hello through shared core"}`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		data, err := b.Call("GET", "inbox", "")
		if err != nil {
			t.Fatal(err)
		}
		var items []struct{ Path, Kind string }
		if err = json.Unmarshal([]byte(data), &items); err != nil {
			t.Fatal(err)
		}
		if len(items) > 0 {
			got, err := os.ReadFile(filepath.Join(dest, items[0].Path))
			if err != nil || items[0].Kind != "text" || string(got) != "hello through shared core" {
				t.Fatalf("unexpected inbox: %s, %v", got, err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for text")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestInspectPairCard(t *testing.T) {
	want := paircard.Card{Name: "Office", Address: "192.168.1.20:49821", Fingerprint: strings.Repeat("ab", 32)}
	wire, err := paircard.Encode(want)
	if err != nil {
		t.Fatal(err)
	}
	data, err := InspectPairCard(wire)
	if err != nil {
		t.Fatal(err)
	}
	var got paircard.Card
	if err = json.Unmarshal([]byte(data), &got); err != nil || got != want {
		t.Fatalf("preview: %#v, %v", got, err)
	}
	if _, err = InspectPairCard("https://example.org"); err == nil {
		t.Fatal("accepted unrelated URI")
	}
}

func TestUniversalAndroidPairingPreview(t *testing.T) {
	identity := paircard.Card{Name: "fixture", Address: "192.168.1.20:49821", Fingerprint: strings.Repeat("ab", 32)}
	const code = "ABCDE-FGHJK"
	expiry := time.Now().Add(time.Minute).Truncate(time.Second).UTC()
	v1, err := paircard.Encode(identity)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := paircard.EncodeOffer(paircard.OfferCard{Identity: identity, Code: code, ExpiresAt: expiry})
	if err != nil {
		t.Fatal(err)
	}
	v3, err := paircard.EncodeRemoteOffer(paircard.RemoteOfferCard{Identity: identity, ClaimAddress: "192.168.1.20:49822", Code: code, ExpiresAt: expiry})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		wire, kind string
		expires    bool
	}{
		{v1, "identity", false}, {v2, "local_offer_identity", true}, {v3, "private_offer", true},
	} {
		got, err := InspectAndroidPairingCard(tc.wire)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]string
		if err := json.Unmarshal([]byte(got), &fields); err != nil {
			t.Fatal(err)
		}
		if fields["kind"] != tc.kind || fields["name"] != identity.Name || fields["address"] != identity.Address ||
			fields["fingerprint"] != identity.Fingerprint || strings.Contains(got, code) || fields["code"] != "" || fields["claim_addr"] != "" {
			t.Fatal("unexpected Android pairing identity preview or leaked pairing secret")
		}
		wantFields := 4
		if tc.expires {
			wantFields++
			if fields["expires_at"] != expiry.Format(time.RFC3339) {
				t.Fatal("expiry not preserved")
			}
		}
		if len(fields) != wantFields {
			t.Fatal("unexpected fields in identity preview")
		}
	}
	expired, err := paircard.EncodeOffer(paircard.OfferCard{Identity: identity, Code: code, ExpiresAt: time.Now().Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	expiredRemote, err := paircard.EncodeRemoteOffer(paircard.RemoteOfferCard{Identity: identity, ClaimAddress: "192.168.1.20:49822", Code: code, ExpiresAt: time.Now().Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	for _, wire := range []string{"https://example.org", expired, expiredRemote} {
		if got, err := InspectAndroidPairingCard(wire); got != "" || err == nil {
			t.Fatal("unrelated or expired QR accepted")
		}
	}
}

// Android may destroy the service independently of the Activity. Starting a
// new binding session over the same private data must not create a new identity
// or forget known devices and work queued for an unavailable peer.
func TestMobileBridgeServiceRestart(t *testing.T) {
	state := t.TempDir()
	peer := Start(t.TempDir(), "127.0.0.1:0", "offline-peer")
	peerStopped := false
	t.Cleanup(func() {
		if !peerStopped {
			peer.Stop()
		}
	})
	peerInfo := awaitStatus(t, peer)

	first := Start(state, "127.0.0.1:0", "phone")
	t.Cleanup(first.Stop)
	before := awaitStatus(t, first)
	payload, err := json.Marshal(peerInfo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = first.Call("POST", "peers", string(payload)); err != nil {
		t.Fatal(err)
	}
	peer.Stop()
	peerStopped = true
	if _, err = first.Call("POST", "send", `{"peer":"offline-peer","kind":"text","text":"queued during service restart"}`); err != nil {
		t.Fatal(err)
	}
	readQueueID := func(session *Session) string {
		t.Helper()
		data, err := session.Call("GET", "queue", "")
		var jobs []struct{ ID string }
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(data), &jobs); err != nil || len(jobs) != 1 || jobs[0].ID == "" {
			t.Fatalf("unexpected queue: %s (%v)", data, err)
		}
		return jobs[0].ID
	}
	wantID := readQueueID(first)
	first.Stop()

	second := Start(state, "127.0.0.1:0", "phone")
	t.Cleanup(second.Stop)
	after := awaitStatus(t, second)
	if before["fingerprint"] != after["fingerprint"] {
		t.Fatal("identity changed after service restart")
	}
	if got := readQueueID(second); got != wantID {
		t.Fatalf("queue ID %q, want %q", got, wantID)
	}
	data, err := second.Call("GET", "peers", "")
	var known []struct{ Fingerprint string }
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(data), &known); err != nil || len(known) != 1 || known[0].Fingerprint != peerInfo["fingerprint"] {
		t.Fatalf("trusted peer did not survive restart: %s (%v)", data, err)
	}
}

func TestAndroidPinnedTrustRequests(t *testing.T) {
	s := Start(t.TempDir(), "127.0.0.1:0", "android")
	defer s.Stop()
	awaitStatus(t, s)
	// These trust API calls do not dial the peer; real transfer tests use two daemons.
	pin, addr := strings.Repeat("ab", 32), "192.0.2.10:49821"
	call := func(route string, payload map[string]any, ok bool) {
		t.Helper()
		b, e := json.Marshal(payload)
		if e != nil {
			t.Fatal(e)
		}
		_, err := s.Call("POST", route, string(b))
		if (err == nil) != ok {
			t.Fatalf("%s: unexpected result: %v", route, err)
		}
	}
	add := map[string]any{"name": "peer", "fingerprint": pin, "address": addr, "require_new": true}
	call("peers", add, true)
	call("peers", add, false)
	edit := map[string]any{"name": "peer", "fingerprint": pin, "require_existing": true,
		"permissions": map[string]bool{"files": true, "text": false, "clipboard": false}}
	call("peers", edit, true)
	payload, e := s.Call("GET", "peers", "")
	var actual []struct {
		Address     string
		Permissions map[string]bool
	}
	if e != nil || json.Unmarshal([]byte(payload), &actual) != nil || len(actual) != 1 ||
		actual[0].Address != addr || !actual[0].Permissions["files"] || actual[0].Permissions["text"] {
		t.Fatalf("permission edit lost route or updated wrong fields: %q (%v)", payload, e)
	}
	errPin := strings.Repeat("0", 64)
	edit["fingerprint"] = errPin
	call("peers", edit, false)
	call("revoke", map[string]any{"name": "peer", "fingerprint": errPin, "require_existing": true}, false)
	call("revoke", map[string]any{"name": "peer", "fingerprint": pin, "require_existing": true}, true)
}

func TestAndroidClipboardOfferBridge(t *testing.T) {
	leftDir, rightDir := t.TempDir(), t.TempDir()
	left := Start(leftDir, "127.0.0.1:0", "android")
	defer left.Stop()
	right := Start(rightDir, "127.0.0.1:0", "desktop")
	defer right.Stop()
	l, r := awaitStatus(t, left), awaitStatus(t, right)
	add := func(s *Session, p map[string]string, clip bool) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"name": p["name"], "address": p["address"], "fingerprint": p["fingerprint"],
			"permissions": map[string]bool{"clipboard": clip},
		})
		if _, err := s.Call("POST", "peers", string(body)); err != nil {
			t.Fatal(err)
		}
	}
	add(left, r, true)
	add(right, l, false)
	if _, err := left.Call("POST", "clipboard/offer", "{}"); err == nil {
		t.Fatal("untyped clipboard operation exposed")
	}
	if _, err := left.OfferClipboard("desktop", "", "wrong"); err == nil {
		t.Fatal("unpinned offer")
	}
	if _, err := left.OfferClipboard("desktop", strings.Repeat("0", 64), "wrong"); err == nil {
		t.Fatal("mismatched pin")
	}
	offer := func(text string) string {
		t.Helper()
		raw, err := left.OfferClipboard("desktop", r["fingerprint"], text)
		var out struct {
			ID string `json:"offer_id"`
		}
		if err != nil || json.Unmarshal([]byte(raw), &out) != nil || out.ID == "" {
			t.Fatalf("offer failed: %v", err)
		}
		return out.ID
	}
	first := offer("first")
	const literal = "<em>literal π\ntext</em>"
	second := offer(literal)
	if yes, err := left.CancelClipboardOffer(first); err != nil || yes {
		t.Fatal("old receipt canceled its replacement", err)
	}
	if _, err := right.PullClipboard("android", l["fingerprint"]); err == nil {
		t.Fatal("denied permission allowed pull")
	}
	add(right, l, true)
	if got, err := right.PullClipboard("android", l["fingerprint"]); err != nil || got != literal {
		t.Fatalf("clipboard value: %q (%v)", got, err)
	}
	if _, err := right.PullClipboard("android", l["fingerprint"]); err == nil {
		t.Fatal("offer replayed")
	}
	if yes, err := left.CancelClipboardOffer(second); err != nil || yes {
		t.Fatal("retrieved receipt reported canceled", err)
	}
	third := offer("drop this")
	if yes, err := left.CancelClipboardOffer(third); err != nil || !yes {
		t.Fatal("exact offer cancellation failed", err)
	}
	if _, err := right.PullClipboard("android", l["fingerprint"]); err == nil {
		t.Fatal("canceled offer delivered")
	}
	for _, s := range []*Session{left, right} {
		if raw, err := s.Call("GET", "inbox", ""); err != nil || strings.TrimSpace(raw) != "[]" {
			t.Fatalf("one-time offer became an inbox item: %s (%v)", raw, err)
		}
	}
}

func TestV11ControlRouteAllowlist(t *testing.T) {
	s := Start(t.TempDir(), "127.0.0.1:0", "android-v11")
	defer s.Stop()
	awaitStatus(t, s)

	// Allowed exact method+path pairs must reach the engine (never "unsupported operation").
	allowed := []struct {
		method, op, body string
	}{
		{"POST", "visibility", `{"mode":"mine"}`},
		{"GET", "remote", ""},
		{"POST", "remote", `{"on":true}`},
		{"GET", "guest", ""},
		{"POST", "guest", `{"paths":[]}`},
		{"DELETE", "guest", ""},
		{"POST", "self/kind", `{"kind":""}`},
		{"POST", "localsend/send", `{"id":"abc","paths":[],"text":"hi"}`},
		{"GET", "clipboard/shared", ""},
		{"POST", "clipboard/shared", `{"on":true}`},
		{"GET", "peers/blocked", ""},
		{"POST", "peers/unblock", `{}`},
	}
	for _, tc := range allowed {
		_, err := s.Call(tc.method, tc.op, tc.body)
		if err != nil && err.Error() == "unsupported operation" {
			t.Fatalf("%s %s was rejected by bindings allowlist", tc.method, tc.op)
		}
	}

	if raw, err := s.Call("GET", "peers/blocked", ""); err != nil || strings.TrimSpace(raw) != "[]" {
		t.Fatalf("GET peers/blocked: got %q (%v)", raw, err)
	}

	// Wrong methods, extra paths, and disallowed clipboard auto routes must stay rejected.
	denied := []struct {
		method, op, body string
	}{
		{"GET", "visibility", ""},
		{"DELETE", "visibility", ""},
		{"DELETE", "remote", ""},
		{"GET", "localsend/send", ""},
		{"DELETE", "clipboard/shared", ""},
		{"POST", "peers/blocked", "{}"},
		{"GET", "peers/unblock", ""},
		{"GET", "clipboard/auto", ""},
		{"POST", "clipboard/auto", `{"action":"status"}`},
		{"POST", "visibility?extra=1", `{"mode":"off"}`},
	}
	for _, tc := range denied {
		if _, err := s.Call(tc.method, tc.op, tc.body); err == nil || err.Error() != "unsupported operation" {
			t.Fatalf("%s %s was not rejected as unsupported: %v", tc.method, tc.op, err)
		}
	}

	// UpdateConfig must still reject clipboard.auto_sync.
	if _, err := s.Call("POST", "config", `{"clipboard":{"auto_sync":true}}`); err == nil {
		t.Fatal("POST config accepted clipboard.auto_sync")
	}
}
