package core

import (
	"encoding/json"
	"net/http"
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
