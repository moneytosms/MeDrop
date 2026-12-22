package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotCommandPinsAndVerifiesReceipt(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(t.TempDir(), "doc.txt")
	payload := []byte("literal data")
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	pin := strings.Repeat("a", 64)
	hash := sha256.Sum256(payload)
	n := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		body, e := io.ReadAll(r.Body)
		q := r.URL.Query()
		if e != nil || !bytes.Equal(body, payload) || r.ContentLength != int64(len(payload)) || r.URL.Path != "/v1/send-snapshot" || r.Header.Get("Authorization") != "Bearer token" || q.Get("fingerprint") != pin || q.Get("sha256") != hex.EncodeToString(hash[:]) || q.Get("name") != "doc.txt" || q.Get("peer") != "desk" {
			t.Error("bad snapshot request")
		}
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]any{"id": "job", "peer": "desk", "target_fingerprint": pin, "kind": "file", "status": "queued", "spooled": n == 1, "files": []map[string]any{{"name": "doc.txt", "size": len(payload), "expected_sha256": hex.EncodeToString(hash[:])}}})
	}))
	defer s.Close()
	for name, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "token"} {
		if e := os.WriteFile(filepath.Join(state, name), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var out bytes.Buffer
	if e := sendSnapshot(t.Context(), state, []string{"--fingerprint", pin, "desk", path}, &out); e != nil || !strings.Contains(out.String(), "job") {
		t.Fatalf("snapshot queue failed: %v", e)
	}
	out.Reset()
	if e := sendSnapshot(t.Context(), state, []string{"--fingerprint", pin, "desk", path}, &out); e == nil || out.Len() != 0 {
		t.Fatal("unverified receipt reported as queued")
	}
	if e := sendSnapshot(t.Context(), state, []string{"--fingerprint", pin, "desk", filepath.Dir(path)}, &out); e == nil || n != 2 {
		t.Fatal("directory accepted")
	}
}
