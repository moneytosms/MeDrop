package core

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewedGroupSendRejectsStaleMembershipAndRePair(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	d := &daemon{dir: t.TempDir(), data: db{Peers: map[string]Peer{"home": {Name: "home", Fingerprint: a, Address: "127.0.0.1:8001"}, "work": {Name: "work", Fingerprint: b, Address: "127.0.0.1:8002"}}, PeerBook: peerBook{Groups: map[string]map[string]string{"team": {"home": a, "work": b}}}}}
	cleanupFixtureStore(t, d)
	path := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(route string, p any, want int) {
		t.Helper()
		raw, e := json.Marshal(p)
		if e != nil {
			t.Fatal(e)
		}
		w := httptest.NewRecorder()
		d.control(w, httptest.NewRequest("POST", "/v1/"+route, strings.NewReader(string(raw))), Peer{})
		if w.Code != want {
			t.Fatalf("%s got %d want %d: %s", route, w.Code, want, w.Body)
		}
	}
	old := map[string]string{"home": a, "work": b}
	req := func(peer, pin string, members map[string]string) map[string]any {
		return map[string]any{"peer": peer, "target_fingerprint": pin, "paths": []string{path}, "group_review": map[string]any{"group": "team", "members": members}}
	}
	// A stale review may still contain the selected live peer. It must not queue.
	call("peer-book", map[string]any{"action": "set-group", "group": "team", "peers": []string{"home"}}, 200)
	call("send", req("home", a, old), 409)
	if len(d.data.Queue) != 0 {
		t.Fatal("stale group queued")
	}
	// Exact guard authorizes only file paths and the reviewed selected pin.
	bad := req("home", a, map[string]string{"home": a})
	bad["paths"] = nil
	bad["text"] = "unexpected"
	call("send", bad, 400)
	bad = req("work", b, map[string]string{"home": a})
	call("send", bad, 400)
	// A cancellation before final commit must not mutate the durable queue.
	good := req("home", a, map[string]string{"home": a})
	raw, _ := json.Marshal(good)
	ctx, stop := context.WithCancel(context.Background())
	stop()
	w := httptest.NewRecorder()
	d.control(w, httptest.NewRequest("POST", "/v1/send", strings.NewReader(string(raw))).WithContext(ctx), Peer{})
	if w.Code != 409 || len(d.data.Queue) != 0 {
		t.Fatal("cancelled guarded enqueue committed", w.Code)
	}
	call("send", good, 202)
	if len(d.data.Queue) != 1 || d.data.Queue[0].Peer != "home" || d.data.Queue[0].TargetFingerprint != a {
		t.Fatal("exact reviewed send missing")
	}
	call("revoke", map[string]any{"name": "home", "fingerprint": a, "require_existing": true}, 200)
	call("peers", map[string]any{"name": "home", "address": "127.0.0.1:8003", "fingerprint": c, "require_new": true}, 200)
	call("peer-book", map[string]any{"action": "set-group", "group": "team", "peers": []string{"home"}}, 200)
	call("send", good, 409)
	if len(d.data.Queue) != 1 {
		t.Fatal("re-pair silently rebound group send")
	}
	call("send", req("home", c, map[string]string{"home": c}), 202)
	if len(d.data.Queue) != 2 || d.data.Queue[1].TargetFingerprint != c {
		t.Fatal("new independently reviewed group didn't queue")
	}
}

func TestReviewedAdHocSendExactSelectedIdentities(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	d := &daemon{dir: t.TempDir(), data: db{Peers: map[string]Peer{"first": {Name: "first", Fingerprint: a}, "second": {Name: "second", Fingerprint: b}, "other": {Name: "other", Fingerprint: c}}}}
	cleanupFixtureStore(t, d)
	path := filepath.Join(t.TempDir(), "file.txt")
	if e := os.WriteFile(path, []byte("file"), 0600); e != nil {
		t.Fatal(e)
	}
	req := func(m map[string]string) int {
		raw, _ := json.Marshal(map[string]any{"peer": "first", "target_fingerprint": a, "paths": []string{path}, "group_review": map[string]any{"ad_hoc": true, "group": "", "members": m}})
		w := httptest.NewRecorder()
		d.control(w, httptest.NewRequest("POST", "/v1/send", strings.NewReader(string(raw))), Peer{})
		return w.Code
	}
	if req(map[string]string{"first": a}) != 400 || req(map[string]string{"first": a, "second": a}) != 400 || req(map[string]string{"first": a, "second": c}) != 409 || len(d.data.Queue) != 0 {
		t.Fatal("unsafe selection accepted")
	}
	if req(map[string]string{"first": a, "second": b}) != 202 || len(d.data.Queue) != 1 || len(d.data.PeerBook.Groups) != 0 {
		t.Fatal("selected enqueue or group mutation")
	}
	d.mu.Lock()
	delete(d.data.Peers, "second")
	d.mu.Unlock()
	if req(map[string]string{"first": a, "second": b}) != 409 || len(d.data.Queue) != 1 {
		t.Fatal("missing selected identity ignored")
	}
}
