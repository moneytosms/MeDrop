package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestForwardInboxCommandRequiresExactReview(t *testing.T) {
	key := strings.Repeat("a", 64) + "-" + strings.Repeat("b", 64) + "-0"
	digest, pin, id := strings.Repeat("c", 64), strings.Repeat("d", 64), strings.Repeat("e", 64)
	var calls atomic.Int32
	var status atomic.Int32
	status.Store(202)
	var body atomic.Value
	body.Store(`{"transfer_id":"` + id + `"}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var q map[string]string
		if r.URL.Path != "/v1/inbox/forward" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer secret" ||
			json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 4 || q["transfer_key"] != key || q["expected_digest"] != digest ||
			q["peer"] != "desk" || q["target_fingerprint"] != pin {
			t.Error("unexpected forward request")
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(int(status.Load()))
		_, _ = w.Write([]byte(body.Load().(string)))
	}))
	defer server.Close()
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "control.addr"), []byte(strings.TrimPrefix(server.URL, "http://")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "control.token"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{key, "--digest", digest, "--peer", "desk", "--fingerprint", pin, "--yes"}
	var out bytes.Buffer
	if err := forwardInbox(t.Context(), state, args[:len(args)-1], true, &out); err == nil {
		t.Fatal("unconfirmed forward accepted")
	}
	bad := append([]string{}, args...)
	bad[6] = "wrong"
	if err := forwardInbox(t.Context(), state, bad, true, &out); err == nil {
		t.Fatal("invalid pin accepted")
	}
	if calls.Load() != 0 || out.Len() != 0 {
		t.Fatal("invalid input contacted daemon")
	}
	if err := forwardInbox(t.Context(), state, args, true, &out); err != nil || strings.TrimSpace(out.String()) != `{"transfer_id":"`+id+`"}` {
		t.Fatalf("forward: %v %s", err, out.String())
	}
	for _, badBody := range []string{`{}`, `{"transfer_id":"` + id + `","transfer_id":"` + id + `"}`, `{"transfer_id":"` + id + `","path":"/"}`} {
		body.Store(badBody)
		out.Reset()
		if err := forwardInbox(t.Context(), state, args, true, &out); err == nil || out.Len() != 0 {
			t.Fatal("malformed receipt accepted")
		}
	}
	body.Store(`{"transfer_id":"` + id + `"}`)
	status.Store(200)
	out.Reset()
	if err := forwardInbox(t.Context(), state, args, true, &out); err == nil || out.Len() != 0 {
		t.Fatal("wrong accepted status")
	}
}
