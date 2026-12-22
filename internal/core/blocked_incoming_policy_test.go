package core

import (
	"encoding/json"
	"testing"
	"time"
)

// Blocking revokes trust just like explicit revoke. Unblocking and re-pairing
// the identical certificate must not revive earlier automatic acceptance.
func TestBlockedPeerCannotReviveIncomingApprovalOverride(t *testing.T) {
	a, b := startDaemonPair(t)
	post(t, b, "/v1/config", map[string]any{"receiving": map[string]bool{"require_approval": true}}, 200)
	before := blockedGet[incomingPolicyView](t, b, "/v1/incoming/policy")
	if len(before.Peers) != 1 || before.Peers[0].Mode != "inherit" {
		t.Fatal("initial policy missing")
	}
	post(t, b, "/v1/incoming/policy", map[string]string{"peer": "A", "fingerprint": a.status.Fingerprint, "revision": before.Revision, "expected_mode": "inherit", "mode": "automatic"}, 200)
	reviewed := blockedGet[incomingPolicyView](t, b, "/v1/incoming/policy")
	if len(reviewed.Peers) != 1 || reviewed.Peers[0].RequireApproval {
		t.Fatal("automatic override not active")
	}
	var blocked BlockedPeer
	if json.Unmarshal(post(t, b, "/v1/peers/block", map[string]string{"name": "A", "fingerprint": a.status.Fingerprint}, 200), &blocked) != nil {
		t.Fatal("block receipt")
	}
	current := blockedGet[incomingPolicyView](t, b, "/v1/incoming/policy")
	if len(current.Peers) != 0 || current.Revision == reviewed.Revision {
		t.Fatal("blocked peer retained review")
	}
	// Check the durable policy map, not merely a filtered API view.
	st, e := openStore(b.dir)
	if e != nil {
		t.Fatal(e)
	}
	saved, e := st.load()
	st.Close()
	if e != nil || len(saved.Config.IncomingPeerPolicies) != 0 {
		t.Fatal("block retained durable override", e)
	}
	post(t, b, "/v1/peers/unblock", map[string]string{"fingerprint": blocked.Fingerprint, "revision": blocked.Revision}, 200)
	post(t, b, "/v1/peers", a.status, 200)
	reset := blockedGet[incomingPolicyView](t, b, "/v1/incoming/policy")
	if len(reset.Peers) != 1 || reset.Peers[0].Mode != "inherit" || !reset.Peers[0].RequireApproval {
		t.Fatal("same identity re-pair revived override")
	}
	post(t, b, "/v1/incoming/policy", map[string]string{"peer": "A", "fingerprint": a.status.Fingerprint, "revision": reviewed.Revision, "expected_mode": "automatic", "mode": "automatic"}, 409)
	post(t, a, "/v1/send", map[string]string{"peer": "B", "kind": "text", "text": "must review after block"}, 202)
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		notices := blockedGet[[]incomingNotice](t, b, "/v1/incoming")
		if len(notices) == 1 && notices[0].State == "pending" {
			if got := blockedGet[[]Item](t, b, "/v1/inbox"); len(got) != 0 {
				t.Fatal("pending transfer bypassed review")
			}
			return
		}
	}
	t.Fatal("re-paired sender not gated")
}
