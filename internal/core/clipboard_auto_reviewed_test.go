package core

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestReviewedAutomaticPolicyAtomicTransition(t *testing.T) {
	a, b := startDaemonPair(t)
	third := b.status
	third.Name = "Other"
	third.Fingerprint = strings.Repeat("c", 64)
	post(t, a, "/v1/peers", third, 200)
	status := func() clipboardAutoStatus {
		t.Helper()
		var s clipboardAutoStatus
		if json.Unmarshal(post(t, a, clipboardAutoPath, map[string]string{"action": "status"}, 200), &s) != nil || !validClipboardAutoPin(s.ReviewRevision) {
			t.Fatal("invalid policy status")
		}
		return s
	}
	change := func(action string, peer Peer, revision string, want int) clipboardAutoStatus {
		t.Helper()
		var s clipboardAutoStatus
		body := post(t, a, clipboardAutoReviewedPath, map[string]string{"action": action, "peer": peer.Name, "fingerprint": peer.Fingerprint, "review_revision": revision}, want)
		if want == 200 && (json.Unmarshal(body, &s) != nil || !validClipboardAutoPin(s.ReviewRevision)) {
			t.Fatal("invalid reviewed response")
		}
		return s
	}
	patch := func(v map[string]any) { post(t, a, "/v1/config", map[string]any{"clipboard": v}, 200) }
	if code, _ := callControl(&testDaemon{addr: a.addr}, http.MethodPost, clipboardAutoReviewedPath, []byte(`{}`)); code != 403 {
		t.Fatal("unauthenticated reviewed update accepted")
	}
	patch(map[string]any{"max_payload_bytes": 1024, "sync_images": true, "history_enabled": true})
	initial := status()
	if initial.Enabled || initial.Peer != "" || initial.Runtime != "not_implemented" {
		t.Fatal("unexpected default policy")
	}
	wrong := b.status
	wrong.Fingerprint = strings.Repeat("f", 64)
	change("enable-target", wrong, initial.ReviewRevision, 409)
	if status() != initial {
		t.Fatal("failed update changed policy")
	}
	active := change("enable-target", b.status, initial.ReviewRevision, 200)
	if !active.Enabled || active.Paused || active.Peer != "B" || active.Fingerprint != b.status.Fingerprint || !active.Eligible || active.ReviewRevision == initial.ReviewRevision || active.Runtime != "not_implemented" {
		t.Fatal("did not enable exact reviewed target")
	}
	change("enable-target", third, initial.ReviewRevision, 409)
	change("pause-target", third, active.ReviewRevision, 409)
	if status() != active {
		t.Fatal("stale or wrong target changed policy")
	}
	// A real ephemeral offer becomes unavailable when the reviewed pause is
	// committed. No intermediate unpinned or stale target is activated.
	var source struct{ Ticket string }
	if json.Unmarshal(post(t, a, clipboardSourcePath, map[string]string{"action": "prepare", "peer": "B", "fingerprint": b.status.Fingerprint}, 200), &source) != nil {
		t.Fatal("prepare failed")
	}
	post(t, a, clipboardSourcePath, map[string]string{"action": "offer", "ticket": source.Ticket, "text": "reviewed policy fixture"}, 200)
	paused := change("pause-target", b.status, active.ReviewRevision, 200)
	if !paused.Enabled || !paused.Paused || paused.Peer != "B" || paused.ReviewRevision == active.ReviewRevision {
		t.Fatal("reviewed pause lost saved target")
	}
	post(t, b, "/v1/clipboard/pull", map[string]string{"peer": "A"}, 404)
	change("enable-target", third, active.ReviewRevision, 409)
	patch(map[string]any{"excluded_apps": []string{"password manager"}})
	excluded := status()
	if !excluded.ExplicitSourceExcluded {
		t.Fatal("exclusion state not reported")
	}
	change("enable-target", third, excluded.ReviewRevision, 409)
	if status() != excluded {
		t.Fatal("excluded source changed saved policy")
	}
	patch(map[string]any{"excluded_apps": []string{}})
	cleared := status()
	if cleared.ExplicitSourceExcluded || cleared.ReviewRevision == paused.ReviewRevision {
		t.Fatal("restoring values revived old review")
	}
	change("enable-target", third, paused.ReviewRevision, 409)
	replaced := change("enable-target", third, cleared.ReviewRevision, 200)
	if !replaced.Enabled || replaced.Paused || replaced.Peer != third.Name || replaced.Fingerprint != third.Fingerprint {
		t.Fatal("replacement target was not exact")
	}
	store, err := openStore(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	durable, err := store.load()
	_ = store.Close()
	if err != nil {
		t.Fatal(err)
	}
	if c := durable.Config.Clipboard; c.AutoTargetPeer != third.Name || c.AutoTargetFingerprint != third.Fingerprint || c.Paused || !c.AutoSync || c.MaxPayloadBytes != 1024 || !c.SyncImages || !c.HistoryEnabled {
		t.Fatal("durable change was not exact or modified unrelated settings")
	}
	// Permission loss on selected target invalidates the review before it
	// can enable or resume a different target.
	third.Permissions = &Permissions{Clipboard: false}
	post(t, a, "/v1/peers", third, 200)
	change("enable-target", b.status, replaced.ReviewRevision, 409)
	if final := status(); final.Peer != "" || !final.Paused || final.Eligible {
		t.Fatal("revocation was not preserved")
	}
}

func TestReviewedAutomaticPolicyStrictRequest(t *testing.T) {
	pin := strings.Repeat("a", 64)
	valid := `{"action":"enable-target","peer":"desk","fingerprint":"` + pin + `","review_revision":"` + pin + `"}`
	if _, ok := decodeReviewedClipboardAutoRequest(strings.NewReader(valid)); !ok {
		t.Fatal("valid request rejected")
	}
	for _, bad := range []string{
		strings.Replace(valid, `"action":"enable-target"`, `"action":"resume"`, 1),
		strings.Replace(valid, `"peer":"desk"`, `"peer":null`, 1),
		strings.Replace(valid, `,"review_revision":"`+pin+`"`, "", 1),
		strings.TrimSuffix(valid, "}") + `,"peer":"other"}`,
		strings.TrimSuffix(valid, "}") + `,"auto_sync":true}`,
		valid + ` {}`,
	} {
		if _, ok := decodeReviewedClipboardAutoRequest(strings.NewReader(bad)); ok {
			t.Fatal("bad request accepted")
		}
	}
}

func TestReviewedAutomaticPolicyRevisionIsProcessLocal(t *testing.T) {
	a, b := new(daemon), new(daemon)
	if a.clipboardAutoStatusLocked().ReviewRevision == b.clipboardAutoStatusLocked().ReviewRevision {
		t.Fatal("policy revision reused across daemon instances")
	}
}

func TestReviewedAutomaticPolicyConcurrentTransition(t *testing.T) {
	a, b := startDaemonPair(t)
	c := b.status
	c.Name = "Other"
	c.Fingerprint = strings.Repeat("d", 64)
	post(t, a, "/v1/peers", c, 200)
	var initial clipboardAutoStatus
	if json.Unmarshal(post(t, a, clipboardAutoPath, map[string]string{"action": "status"}, 200), &initial) != nil {
		t.Fatal("missing review status")
	}
	type result struct {
		peer Peer
		code int
	}
	done := make(chan result, 2)
	start := make(chan struct{})
	for _, p := range []Peer{b.status, c} {
		go func(peer Peer) {
			<-start
			body, _ := json.Marshal(map[string]string{"action": "enable-target", "peer": peer.Name, "fingerprint": peer.Fingerprint, "review_revision": initial.ReviewRevision})
			code, _ := callControl(a, http.MethodPost, clipboardAutoReviewedPath, body)
			done <- result{peer, code}
		}(p)
	}
	close(start)
	first, second := <-done, <-done
	if first.code != 200 {
		first, second = second, first
	}
	if first.code != 200 || second.code != 409 {
		t.Fatalf("expected exactly one guarded transition: %d and %d", first.code, second.code)
	}
	var current clipboardAutoStatus
	if json.Unmarshal(post(t, a, clipboardAutoPath, map[string]string{"action": "status"}, 200), &current) != nil || current.Peer != first.peer.Name || current.Fingerprint != first.peer.Fingerprint || !current.Enabled || current.Paused || current.ReviewRevision == initial.ReviewRevision {
		t.Fatal("final policy was not the winning exact target")
	}
}
