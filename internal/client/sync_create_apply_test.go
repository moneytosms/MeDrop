package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPreparedCreateOnlyAttemptsExactBytesOnce(t *testing.T) {
	data := []byte("frozen bytes")
	sum := sha256.Sum256(data)
	q := ReviewedCreateRequest{Peer: "peer", Pin: strings.Repeat("a", 64), Grant: "docs",
		Revision: strings.Repeat("b", 64), Name: "selected.bin", Size: int64(len(data)), Digest: hex.EncodeToString(sum[:])}
	token := strings.Repeat("c", 64)
	var mutations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing authorization")
		}
		switch req.Method + " " + req.URL.Path {
		case "POST /v1/sync/prepare-create":
			var got ReviewedCreateRequest
			if json.NewDecoder(req.Body).Decode(&got) != nil || got != q {
				t.Error("incorrect preparation")
			}
			_ = json.NewEncoder(w).Encode(struct {
				ReviewedCreateRequest
				Token   string    `json:"token"`
				Expires time.Time `json:"expires_at"`
			}{q, token, time.Now().UTC().Add(45 * time.Second)})
		case "PUT /v1/sync/apply-create":
			mutations.Add(1)
			body, err := io.ReadAll(req.Body)
			if err != nil || string(body) != string(data) || req.ContentLength != q.Size ||
				req.Header.Get("X-Sync-Create-Token") != token || req.URL.RawQuery != "" {
				t.Error("incorrect reviewed apply")
			}
			w.Header().Set("Location", "/v1/sync")
			w.WriteHeader(http.StatusTemporaryRedirect)
			fmt.Fprint(w, token)
		default:
			t.Error("unexpected legacy or redirected request")
		}
	}))
	defer server.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	prepared, err := PrepareReviewedCreate(ctx, state, q)
	if err != nil {
		t.Fatal(err)
	}
	if mutations.Load() != 0 {
		t.Fatal("preparing wrote to the receiver")
	}
	if err = prepared.Apply(ctx, []byte("changed byte")); err == nil || mutations.Load() != 0 {
		t.Fatal("changed snapshot was submitted")
	}
	if err = prepared.Apply(ctx, data); err == nil || strings.Contains(err.Error(), token) ||
		!strings.Contains(err.Error(), "could not confirm") {
		t.Fatalf("invalid or leaked unknown outcome: %v", err)
	}
	if err = prepared.Apply(ctx, data); err == nil || mutations.Load() != 1 {
		t.Fatalf("replayed operation: %v, requests %d", err, mutations.Load())
	}
}

func TestReviewedCreateBodyStopsReadingBeforeSnapshotCleanup(t *testing.T) {
	snapshot := []byte("reviewed")
	body := &reviewedCreateBody{reader: bytes.NewReader(snapshot)}
	got := make([]byte, 1)
	if n, err := body.Read(got); n != 1 || err != nil || got[0] != 'r' {
		t.Fatalf("initial read: %q %v", got, err)
	}
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	clear(snapshot)
	if n, err := body.Read(got); n != 0 || err != io.ErrClosedPipe {
		t.Fatalf("read after cleanup: %d %v", n, err)
	}
}
