package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestArchiveInboxCommands(t *testing.T) {
	key := strings.Repeat("a", 64) + "-" + strings.Repeat("b", 64) + "-0"
	digest := strings.Repeat("c", 64)
	var touches atomic.Int32
	var reply atomic.Value
	reply.Store(`{"restored":true}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("missing token")
		}
		if r.Method == "GET" && r.URL.Path == "/v1/inbox/archived" {
			fmt.Fprintf(w, `[{"transfer_key":%q,"digest":%q,"size":1,"name":"fixture","path":"must not expose"}]`, key, digest)
			return
		}
		touches.Add(1)
		var request map[string]string
		if r.Method != "POST" || r.URL.Path != "/v1/inbox/restore" || json.NewDecoder(r.Body).Decode(&request) != nil || len(request) != 2 || request["transfer_key"] != key || request["expected_digest"] != digest {
			t.Error("wrong restore request")
		}
		fmt.Fprint(w, reply.Load())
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
	if err := listArchivedInbox(t.Context(), state, true, &out); err != nil || !strings.Contains(out.String(), key) || strings.Contains(out.String(), "must not expose") {
		t.Fatalf("archive %v %s", err, out.String())
	}
	out.Reset()
	if err := restoreInbox(t.Context(), state, []string{key, "--digest", digest}, true, &out); err == nil || touches.Load() != 0 {
		t.Fatal("confirmation bypass")
	}
	args := []string{key, "--digest", digest, "--yes"}
	if err := restoreInbox(t.Context(), state, args, true, &out); err != nil || strings.TrimSpace(out.String()) != `{"restored":true}` {
		t.Fatalf("restore %v %s", err, out.String())
	}
	for _, bad := range []string{`{}`, `{"restored":false}`, `{"restored":true,"restored":false}`, `{"restored":true,"path":"x"}`} {
		reply.Store(bad)
		out.Reset()
		if err := restoreInbox(t.Context(), state, args, true, &out); err == nil || out.Len() != 0 {
			t.Fatal("unconfirmed success")
		}
	}
}
