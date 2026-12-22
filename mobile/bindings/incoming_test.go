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
	"time"

	"deviceshare/internal/client"
)

func TestNativeIncomingBindings(t *testing.T) {
	state := t.TempDir()
	pin := strings.Repeat("a", 64)
	id := strings.Repeat("b", 64)
	n := client.IncomingNotice{ID: id, Peer: "desk", Fingerprint: pin, TransferKey: pin + "-" + strings.Repeat("c", 64) + "-0", Name: "a.txt", Kind: "file", Digest: strings.Repeat("d", 64), Size: 7, ConflictPolicy: "reject", State: "pending", Expires: time.Now().Add(time.Minute)}
	var posts atomic.Int32
	var policy atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("bad control auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/incoming":
			json.NewEncoder(w).Encode([]client.IncomingNotice{n})
		case "POST /v1/incoming/decision":
			posts.Add(1)
			var req map[string]string
			if json.NewDecoder(r.Body).Decode(&req) != nil || len(req) != 2 || req["id"] != id || req["action"] != "approve" {
				t.Error("wrong exact decision")
			}
			json.NewEncoder(w).Encode(map[string]string{"id": id, "state": "approved"})
		case "GET /v1/config":
			json.NewEncoder(w).Encode(map[string]any{"receiving": map[string]bool{"require_approval": policy.Load()}})
		case "POST /v1/config":
			var req map[string]map[string]bool
			if json.NewDecoder(r.Body).Decode(&req) != nil || len(req) != 1 || len(req["receiving"]) != 1 || !req["receiving"]["require_approval"] {
				t.Error("wrong partial config")
			}
			policy.Store(true)
			json.NewEncoder(w).Encode(map[string]any{"receiving": map[string]bool{"require_approval": true}})
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	s := Session{state: state, ctx: t.Context()}
	raw, e := s.IncomingRequests()
	if e != nil || !strings.Contains(raw, id) {
		t.Fatal("requests failed", e)
	}
	if p, e := s.IncomingApprovalPolicy(); e != nil || p {
		t.Fatal("policy false not found", e)
	}
	if p, e := s.SetIncomingApprovalPolicy(true); e != nil || !p {
		t.Fatal("confirmed policy missing", e)
	}
	if _, e = s.DecideIncoming(id, "approve", "approved"); e == nil || posts.Load() != 0 {
		t.Fatal("stale state sent decision")
	}
	if _, e = s.DecideIncoming(pin, "approve", "pending"); e == nil || posts.Load() != 0 {
		t.Fatal("stale ID sent decision")
	}
	if reply, e := s.DecideIncoming(id, "approve", "pending"); e != nil || reply != "approved" || posts.Load() != 1 {
		t.Fatal("exact approval failed", e)
	}
	for _, raw := range []string{`{}`, `{"receiving":{"require_approval":null}}`, `{"receiving":{"require_approval":"false"}}`} {
		if _, e = parseIncomingPolicy([]byte(raw)); e == nil {
			t.Fatal("invalid policy accepted")
		}
	}
}
