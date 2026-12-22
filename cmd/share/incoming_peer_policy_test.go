package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"deviceshare/internal/client"
)

func TestIncomingPeerPolicyCLIReview(t *testing.T) {
	state := t.TempDir()
	pin := strings.Repeat("a", 64)
	revision := strings.Repeat("b", 64)
	newRev := strings.Repeat("c", 64)
	peer := "desk\x1b[0m"
	no := false
	yes := true
	p := client.IncomingPeerPolicyRow{Peer: peer, Fingerprint: pin, Mode: "inherit", RequireApproval: &no}
	v := client.IncomingPolicyView{Revision: revision, DefaultRequireApproval: &no, Peers: []client.IncomingPeerPolicyRow{p}}
	var posts atomic.Int32
	var stale atomic.Bool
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
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 5 || q["peer"] != peer || q["fingerprint"] != pin || q["revision"] != revision || q["expected_mode"] != "inherit" || q["mode"] != "manual" {
				t.Error("invalid exact policy patch")
			}
			if stale.Load() {
				w.WriteHeader(409)
				return
			}
			json.NewEncoder(w).Encode(struct {
				Revision string `json:"revision"`
				client.IncomingPeerPolicyRow
			}{newRev, client.IncomingPeerPolicyRow{Peer: peer, Fingerprint: pin, Mode: "manual", RequireApproval: &yes}})
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for name, val := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, name), []byte(val), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var out bytes.Buffer
	approve := false
	reviews := 0
	confirm := func(_ context.Context, _ io.Reader, _ io.Writer, v client.IncomingPolicyView, p client.IncomingPeerPolicyRow, mode string) bool {
		reviews++
		prompt := incomingPeerPolicyPrompt(v, p, mode)
		if strings.Contains(prompt, "\x1b") || !strings.Contains(prompt, pin) || !strings.Contains(prompt, "queued items") {
			t.Error("unsafe or incomplete review")
		}
		return approve
	}
	run := func(machine, tty bool, args ...string) error {
		out.Reset()
		return runIncomingPeerPolicy(t.Context(), state, machine, tty, args, strings.NewReader(""), &out, confirm)
	}
	if e := run(false, false, "list"); e != nil || strings.Contains(out.String(), "\x1b") {
		t.Fatal("unsafe listing", e)
	}
	if e := run(true, false, "list"); e != nil || !strings.Contains(out.String(), revision) {
		t.Fatal("machine list missing review revision", e)
	}
	if e := run(true, true, "set", peer, "manual"); e == nil || posts.Load() != 0 || reviews != 0 {
		t.Fatal("blind policy change")
	}
	if e := run(false, true, "set", peer, "manual"); e != nil || posts.Load() != 0 || reviews != 1 {
		t.Fatal("cancelled review changed policy", e)
	}
	approve = true
	if e := run(false, true, "set", peer, "manual"); e != nil || posts.Load() != 1 || !strings.Contains(out.String(), "saved") {
		t.Fatal("reviewed exact policy failed", e)
	}
	stale.Store(true)
	if e := run(false, true, "set", peer, "manual"); e == nil || posts.Load() != 2 || strings.Contains(out.String(), "saved") {
		t.Fatal("stale receipt falsely confirmed")
	}
}
