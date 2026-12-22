package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestIncomingPeerPolicyExactRevisionAndEffectiveGate(t *testing.T) {
	a, b := startDaemonPair(t)
	view := func() incomingPolicyView {
		t.Helper()
		code, raw := callControl(b, "GET", "/v1/incoming/policy", nil)
		var v incomingPolicyView
		if code != 200 || json.Unmarshal(raw, &v) != nil || len(v.Peers) != 1 || v.Peers[0].Fingerprint != a.status.Fingerprint || !validReceivingFingerprint(v.Revision) {
			t.Fatalf("bad policy view %d %s", code, raw)
		}
		return v
	}
	set := func(v incomingPolicyView, mode, pin string, want int) {
		t.Helper()
		post(t, b, "/v1/incoming/policy", map[string]string{"peer": "A", "fingerprint": pin, "revision": v.Revision, "expected_mode": v.Peers[0].Mode, "mode": mode}, want)
	}
	first := view()
	if first.DefaultRequireApproval || first.Peers[0].RequireApproval || first.Peers[0].Mode != "inherit" {
		t.Fatal("wrong compatibility defaults")
	}
	set(first, "manual", strings.Repeat("a", 64), 409)
	set(first, "manual", a.status.Fingerprint, 200)
	second := view()
	if second.Revision == first.Revision || !second.Peers[0].RequireApproval || second.Peers[0].Mode != "manual" {
		t.Fatal("manual override absent")
	}
	set(first, "automatic", a.status.Fingerprint, 409)
	// Configured folder updates must not clear an independent approval override.
	folder := canonicalTempDir(t)
	post(t, b, "/v1/config", map[string]any{"per_peer": map[string]any{"A": map[string]string{"receiving_dir": folder}}}, 200)
	post(t, b, "/v1/config", map[string]any{"per_peer": map[string]any{"A": map[string]string{"receiving_dir": ""}}}, 200)
	if v := view(); v.Peers[0].Mode != "manual" {
		t.Fatal("folder reset changed independent approval policy")
	}
	st, e := openStore(b.dir)
	if e != nil {
		t.Fatal(e)
	}
	dbState, e := st.load()
	st.Close()
	if e != nil || dbState.Config.IncomingPeerPolicies["A"].Mode != "manual" || dbState.Config.IncomingPeerPolicies["A"].Fingerprint != a.status.Fingerprint {
		t.Fatal("override not durable", e)
	}
	// Global false does not bypass the per-device manual override.
	post(t, a, "/v1/send", map[string]string{"peer": "B", "kind": "text", "text": "manual first"}, 202)
	rows := func() []incomingNotice {
		t.Helper()
		code, raw := callControl(b, "GET", "/v1/incoming", nil)
		var r []incomingNotice
		if code != 200 || json.Unmarshal(raw, &r) != nil {
			t.Fatal("incoming rows unavailable")
		}
		return r
	}
	var pending []incomingNotice
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		if pending = rows(); len(pending) > 0 {
			break
		}
	}
	if len(pending) != 1 || pending[0].State != "pending" {
		t.Fatal("manual override failed to gate")
	}
	post(t, b, "/v1/incoming/decision", map[string]string{"id": pending[0].ID, "action": "approve"}, 200)
	countInbox := func(want int) {
		t.Helper()
		for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
			c, raw := callControl(b, "GET", "/v1/inbox", nil)
			var r []Item
			if c == 200 && json.Unmarshal(raw, &r) == nil && len(r) == want {
				return
			}
		}
		t.Fatal("expected inbox count", want)
	}
	countInbox(1)
	post(t, b, "/v1/config", map[string]any{"receiving": map[string]bool{"require_approval": true}}, 200)
	beforeAuto := view()
	set(beforeAuto, "automatic", a.status.Fingerprint, 200)
	if v := view(); !v.DefaultRequireApproval || v.Peers[0].RequireApproval || v.Peers[0].Mode != "automatic" {
		t.Fatal("explicit automatic override absent")
	}
	post(t, a, "/v1/send", map[string]string{"peer": "B", "kind": "text", "text": "automatic second"}, 202)
	countInbox(2)
	if len(rows()) != 0 {
		t.Fatal("explicit automatic peer created pending notice")
	}
	stale := view()
	post(t, b, "/v1/revoke", map[string]string{"name": "A", "fingerprint": a.status.Fingerprint}, 200)
	post(t, b, "/v1/peers", a.status, 200)
	reset := view()
	if reset.Peers[0].Mode != "inherit" || !reset.Peers[0].RequireApproval {
		t.Fatal("revocation resurrected override")
	}
	set(stale, "automatic", a.status.Fingerprint, 409)
	post(t, b, "/v1/config", map[string]any{"incoming_peer_policies": map[string]string{"A": "automatic"}}, 400)
}

func TestIncomingPeerPolicyPrunesOrphanAndInvalidatesApproval(t *testing.T) {
	pin := strings.Repeat("a", 64)
	d := daemon{data: db{Config: DaemonConfig{Receiving: ReceivingSettings{RequireApproval: true}, IncomingPeerPolicies: map[string]IncomingPeerPolicy{"A": {Fingerprint: pin, Mode: "automatic"}}}}}
	normalizeLoadedDB(&d.data)
	if len(d.data.Config.IncomingPeerPolicies) != 0 {
		t.Fatal("orphan policy restored")
	}
	d.data.Peers["A"] = Peer{Name: "A", Fingerprint: pin}
	n := incomingNotice{Peer: "A", Fingerprint: pin, TransferKey: "one", State: "pending"}
	d.incomingApprovals = map[string]incomingNotice{"one": n}
	revision := d.incomingPolicyRevisionLocked()
	d.invalidateIncomingApprovalsLocked()
	if len(d.incomingApprovals) != 0 || d.incomingPolicyRevisionLocked() == revision {
		t.Fatal("policy change did not invalidate reviews")
	}
	if !d.requiresIncomingApprovalLocked("A", pin) {
		t.Fatal("global default lost")
	}
}
