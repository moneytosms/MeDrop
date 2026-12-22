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

func TestDismissInboxCommand(t *testing.T) {
	key := strings.Repeat("a", 64) + "-" + strings.Repeat("b", 64) + "-0"
	digest := strings.Repeat("c", 64)
	var calls atomic.Int32
	var reply atomic.Value
	reply.Store(`{"dismissed":true}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var payload map[string]string
		if r.Method != "POST" || r.URL.Path != "/v1/inbox/dismiss" || r.Header.Get("Authorization") != "Bearer secret" || json.NewDecoder(r.Body).Decode(&payload) != nil || len(payload) != 2 || payload["transfer_key"] != key || payload["expected_digest"] != digest {
			t.Error("unexpected dismissal request")
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(reply.Load().(string)))
	}))
	defer server.Close()
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "control.addr"), []byte(strings.TrimPrefix(server.URL, "http://")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "control.token"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	for _, argv := range [][]string{{key, "--digest", digest}, {key, "--digest", digest, "--yes", "extra"}, {key, "--hash", digest, "--yes"}, {"bad", "--digest", digest, "--yes"}, {key, "--digest", "bad", "--yes"}} {
		if err := dismissInbox(t.Context(), state, argv, true, &out); err == nil {
			t.Fatal("invalid confirmation accepted")
		}
	}
	if calls.Load() != 0 || out.Len() != 0 {
		t.Fatal("invalid command contacted daemon or printed success")
	}
	args := []string{key, "--digest", digest, "--yes"}
	if err := dismissInbox(t.Context(), state, args, true, &out); err != nil || strings.TrimSpace(out.String()) != `{"dismissed":true}` {
		t.Fatalf("dismissal: %v %q", err, out.String())
	}
	for _, bad := range []string{`{}`, `{"dismissed":false}`, `{"dismissed":false,"dismissed":true}`, `{"dismissed":true,"path":"untrusted"}`, `{"dismissed":true}{}`} {
		reply.Store(bad)
		out.Reset()
		if err := dismissInbox(t.Context(), state, args, true, &out); err == nil || out.Len() != 0 {
			t.Fatal("invalid response accepted")
		}
	}
	if calls.Load() != 6 {
		t.Fatalf("unexpected call count %d", calls.Load())
	}
}

func TestInboxDismissCompletion(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		var out bytes.Buffer
		if err := writeCompletion(&out, shell); err != nil || !strings.Contains(out.String(), "read save dismiss") || !strings.Contains(out.String(), "digest") || !strings.Contains(out.String(), "yes") {
			t.Fatalf("missing inbox dismissal completion: %s", shell)
		}
	}
}
