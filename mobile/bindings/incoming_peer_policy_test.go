package bindings

import (
	"deviceshare/internal/client"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNativeIncomingPeerPolicyBindings(t *testing.T) {
	state := t.TempDir()
	pin := strings.Repeat("a", 64)
	rev := strings.Repeat("b", 64)
	newRev := strings.Repeat("c", 64)
	yes, no := true, false
	v := client.IncomingPolicyView{Revision: rev, DefaultRequireApproval: &yes, Peers: []client.IncomingPeerPolicyRow{{Peer: "desk", Fingerprint: pin, Mode: "inherit", RequireApproval: &yes}}}
	var posts atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("bad auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/incoming/policy":
			json.NewEncoder(w).Encode(v)
		case "POST /v1/incoming/policy":
			posts.Add(1)
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 5 || q["peer"] != "desk" || q["fingerprint"] != pin || q["revision"] != rev || q["expected_mode"] != "inherit" || q["mode"] != "automatic" {
				t.Error("wrong exact request")
			}
			json.NewEncoder(w).Encode(struct {
				Revision string `json:"revision"`
				client.IncomingPeerPolicyRow
			}{newRev, client.IncomingPeerPolicyRow{Peer: "desk", Fingerprint: pin, Mode: "automatic", RequireApproval: &no}})
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for k, val := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, k), []byte(val), 0600); e != nil {
			t.Fatal(e)
		}
	}
	s := Session{state: state, ctx: t.Context()}
	raw, e := s.IncomingPeerPolicies()
	if e != nil || !strings.Contains(raw, rev) {
		t.Fatal("policy list unavailable", e)
	}
	if _, e = s.SetIncomingPeerPolicy("desk", pin, newRev, "inherit", "automatic"); e == nil || posts.Load() != 0 {
		t.Fatal("stale revision submitted")
	}
	if _, e = s.SetIncomingPeerPolicy("desk", newRev, rev, "inherit", "automatic"); e == nil || posts.Load() != 0 {
		t.Fatal("wrong pin submitted")
	}
	if got, e := s.SetIncomingPeerPolicy("desk", pin, rev, "inherit", "automatic"); e != nil || got != "automatic" || posts.Load() != 1 {
		t.Fatal("exact policy failed", e)
	}
}
