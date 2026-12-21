package core

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestClipboardAutoControlPinnedExplicitTarget(t *testing.T) {
	a, b := startDaemonPair(t)
	status := func(action string, want int) clipboardAutoStatus {
		t.Helper()
		data := post(t, a, clipboardAutoPath, map[string]string{"action": action}, want)
		var out clipboardAutoStatus
		if want == 200 && json.Unmarshal(data, &out) != nil {
			t.Fatal("invalid status")
		}
		return out
	}
	selectPeer := func(pin string, want int) {
		t.Helper()
		post(t, a, clipboardAutoPath, map[string]string{"action": "select", "peer": "B", "fingerprint": pin}, want)
	}
	if code, _ := callControl(&testDaemon{addr: a.addr}, http.MethodPost, clipboardAutoPath, []byte(`{"action":"status"}`)); code != 403 {
		t.Fatal("unauthenticated control accepted")
	}
	if code, _ := callControl(a, http.MethodGet, clipboardAutoPath, nil); code != 405 {
		t.Fatal("GET not rejected")
	}
	if s := status("status", 200); s.Enabled || s.Eligible || s.Peer != "" || s.Runtime != "not_implemented" || s.RuntimeReason != "source_provenance_unavailable" {
		t.Fatal("unexpected initial state")
	}
	post(t, a, clipboardAutoPath, map[string]string{"action": "pause", "peer": "B"}, 400)
	selectPeer("ab", 400)
	selectPeer(strings.Repeat("e", 64), 409)
	status("resume", 409)
	selectPeer(b.status.Fingerprint, 200)
	if s := status("status", 200); s.Enabled || !s.Paused || !s.Eligible || s.Fingerprint != b.status.Fingerprint {
		t.Fatal("bad selection")
	}
	post(t, a, "/v1/config", map[string]any{"clipboard": map[string]any{"auto_sync": true}}, 200)
	if s := status("resume", 200); s.Paused || !s.Enabled || s.Runtime != "not_implemented" || s.RuntimeReason != "source_provenance_unavailable" {
		t.Fatal("bad configured resume")
	}
	if s := status("pause", 200); !s.Paused {
		t.Fatal("pause lost")
	}
	store, err := openStore(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := store.load()
	_ = store.Close()
	if err != nil {
		t.Fatal(err)
	}
	if c := data.Config.Clipboard; !c.Paused || !c.AutoSync || c.AutoTargetPeer != "B" || c.AutoTargetFingerprint != b.status.Fingerprint {
		t.Fatal("lost SQLite selection")
	}
	denied := b.status
	denied.Permissions = &Permissions{Clipboard: false}
	post(t, a, "/v1/peers", denied, 200)
	if status("status", 200).Eligible {
		t.Fatal("revoked clipboard permission still eligible")
	}
	status("resume", 409)
	selectPeer(b.status.Fingerprint, 409)
	allowed := b.status
	allowed.Permissions = &Permissions{Clipboard: true}
	post(t, a, "/v1/peers", allowed, 200)
	if s := status("status", 200); s.Peer != "" || s.Eligible || !s.Paused {
		t.Fatal("permission restoration revived a stale selection")
	}
	selectPeer(b.status.Fingerprint, 200)

	post(t, a, "/v1/revoke", map[string]string{"name": "B", "fingerprint": b.status.Fingerprint}, 200)
	if status("status", 200).Eligible {
		t.Fatal("revoked peer still eligible")
	}
	if s := status("clear", 200); !s.Paused || s.Eligible || s.Peer != "" || s.Fingerprint != "" {
		t.Fatal("clear retained target")
	}
}

func TestClipboardAutoResumeReviewed(t *testing.T) {
	a, b := startDaemonPair(t)
	const configPath = "/v1/config"
	patchConfig := func(clipboard map[string]any) {
		t.Helper()
		post(t, a, configPath, map[string]any{"clipboard": clipboard}, 200)
	}
	currentConfig := func() ClipboardSettings {
		t.Helper()
		code, body := callControl(a, http.MethodGet, configPath, nil)
		var c struct{ Clipboard ClipboardSettings }
		if code != 200 || json.Unmarshal(body, &c) != nil {
			t.Fatalf("could not read config (status %d)", code)
		}
		return c.Clipboard
	}
	unchanged := func(prior ClipboardSettings) {
		t.Helper()
		if !reflect.DeepEqual(currentConfig(), prior) {
			t.Fatal("rejected operation changed saved clipboard policy")
		}
	}
	action := func(op string, target Peer, want int) []byte {
		t.Helper()
		return post(t, a, clipboardAutoPath, map[string]string{
			"action": op, "peer": target.Name, "fingerprint": target.Fingerprint,
		}, want)
	}
	action("select", b.status, 200)
	prior := currentConfig()
	action("resume-reviewed", b.status, 409)
	unchanged(prior)
	patchConfig(map[string]any{"auto_sync": true, "sync_images": true, "sync_html": true, "max_payload_bytes": 4096})

	// An eligible saved replacement must remain paused when an earlier review submits.
	c := b.status
	c.Name, c.Fingerprint = "C", strings.Repeat("a", 64)
	post(t, a, "/v1/peers", c, 200)
	action("select", c, 200)
	prior = currentConfig()
	action("resume-reviewed", b.status, 409)
	unchanged(prior)
	wrongPin := c
	wrongPin.Fingerprint = b.status.Fingerprint
	action("resume-reviewed", wrongPin, 409)
	unchanged(prior)

	// All malformed forms are rejected before any state changes, including an
	// ambiguous duplicate action that otherwise looks like an ordinary resume.
	pin := c.Fingerprint
	for _, bad := range []string{
		`{"action":"resume-reviewed","peer":"C"}`,
		`{"action":"resume-reviewed","peer":"C","fingerprint":null}`,
		`{"action":"resume-reviewed","peer":"C","fingerprint":"` + strings.ToUpper(pin) + `"}`,
		`{"action":"resume-reviewed","peer":"C","fingerprint":"` + pin + `","other":true}`,
		`{"action":"resume-reviewed","peer":"B","peer":"C","fingerprint":"` + pin + `"}`,
		`{"action":"resume-reviewed","peer":"C","fingerprint":"` + pin + `"}{}`,
		`{"action":"resume-reviewed","action":"resume"}`,
	} {
		if code, _ := callControl(a, http.MethodPost, clipboardAutoPath, []byte(bad)); code != 400 {
			t.Fatalf("malformed reviewed resume status: got %d want 400", code)
		}
		unchanged(prior)
	}

	denied := c
	denied.Permissions = &Permissions{Clipboard: false}
	post(t, a, "/v1/peers", denied, 200)
	prior = currentConfig()
	action("resume-reviewed", c, 409)
	unchanged(prior)

	action("select", b.status, 200)
	prior = currentConfig()
	var s clipboardAutoStatus
	if err := json.Unmarshal(action("resume-reviewed", b.status, 200), &s); err != nil {
		t.Fatal(err)
	}
	if !s.Enabled || s.Paused || !s.Eligible || s.Peer != b.status.Name || s.Fingerprint != b.status.Fingerprint ||
		s.Runtime != "not_implemented" || s.RuntimeReason != "source_provenance_unavailable" {
		t.Fatal("reviewed resume did not report unchanged watcher availability")
	}
	prior.Paused = false
	unchanged(prior)
	action("resume-reviewed", b.status, 409)
	unchanged(prior)
	store, err := openStore(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	data, err := store.load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(data.Config.Clipboard, prior) {
		t.Fatal("reviewed resume not persisted exactly")
	}
}
