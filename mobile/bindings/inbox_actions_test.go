package bindings

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestInboxRecordActionsBindingExactReview(t *testing.T) {
	state := t.TempDir()
	key := strings.Repeat("a", 64) + "-" + strings.Repeat("b", 64) + "-0"
	digest, pin, id := strings.Repeat("c", 64), strings.Repeat("d", 64), strings.Repeat("e", 64)
	var dismisses, forwards atomic.Int32
	var malformed atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" || r.Method != http.MethodPost {
			t.Error("bad authenticated action")
		}
		var q map[string]string
		if json.NewDecoder(r.Body).Decode(&q) != nil || q["transfer_key"] != key || q["expected_digest"] != digest {
			t.Error("wrong inbox receipt")
		}
		switch r.URL.Path {
		case "/v1/inbox/dismiss":
			dismisses.Add(1)
			if len(q) != 2 {
				t.Error("dismiss sent extra fields")
			}
			json.NewEncoder(w).Encode(map[string]bool{"dismissed": !malformed.Load()})
		case "/v1/inbox/forward":
			forwards.Add(1)
			if len(q) != 4 || q["peer"] != "desk" || q["target_fingerprint"] != pin {
				t.Error("forward sent wrong recipient or arbitrary path")
			}
			w.WriteHeader(http.StatusAccepted)
			if malformed.Load() {
				json.NewEncoder(w).Encode(map[string]string{"transfer_id": "bad"})
			} else {
				json.NewEncoder(w).Encode(map[string]string{"transfer_id": id})
			}
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer h.Close()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	s := Session{state: state, ctx: t.Context()}
	if ok, e := s.DismissInbox("/arbitrary/path", digest); ok || e == nil || dismisses.Load() != 0 {
		t.Fatal("invalid record dismissal reached daemon")
	}
	if got, e := s.ForwardInbox(key, digest, "desk", "wrong-pin"); got != "" || e == nil || forwards.Load() != 0 {
		t.Fatal("invalid recipient reached daemon")
	}
	if ok, e := s.DismissInbox(key, digest); e != nil || !ok || dismisses.Load() != 1 {
		t.Fatal("confirmed dismissal failed", e)
	}
	if got, e := s.ForwardInbox(key, digest, "desk", pin); e != nil || got != id || forwards.Load() != 1 {
		t.Fatal("confirmed queue receipt failed", e)
	}
	malformed.Store(true)
	if ok, e := s.DismissInbox(key, digest); ok || e == nil || dismisses.Load() != 2 {
		t.Fatal("unconfirmed dismissal accepted or replayed")
	}
	if got, e := s.ForwardInbox(key, digest, "desk", pin); got != "" || e == nil || forwards.Load() != 2 {
		t.Fatal("unconfirmed forward accepted or replayed")
	}
}
