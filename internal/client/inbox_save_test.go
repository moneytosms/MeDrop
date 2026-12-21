package client

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveInboxSelectedReceiptAndNoReplace(t *testing.T) {
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	contents := []byte("known received data")
	receipt := InboxReceipt{Key: "transfer", Path: "inbox/received", Name: "report", Sender: "desk",
		Size: int64(len(contents)), Digest: fmt.Sprintf("%x", sha256.Sum256(contents))}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/inbox" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("unexpected inbox request")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewEncoder(w).Encode([]InboxReceipt{receipt}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	for file, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "test-token"} {
		if err := os.WriteFile(filepath.Join(state, file), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(state, "inbox"), 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(state, filepath.FromSlash(receipt.Path))
	if err := os.WriteFile(source, contents, 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	target := filepath.Join(state, "export copy")
	selected := receipt
	selected.Sender = "other desk"
	if _, _, err := SaveInbox(ctx, state, receipt.Key, target, &selected); err == nil || !strings.Contains(err.Error(), "receipt changed") {
		t.Fatalf("wanted stale receipt error, got %v", err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("stale receipt produced output: %v", err)
	}
	saved, size, err := SaveInbox(ctx, state, receipt.Key, target, &receipt)
	if err != nil || saved != target || size != int64(len(contents)) {
		t.Fatalf("save = %q, %d, %v", saved, size, err)
	}
	readExact := func(file string, want []byte) {
		t.Helper()
		if got, err := os.ReadFile(file); err != nil || string(got) != string(want) {
			t.Fatalf("read %q: %q, %v; want %q", file, got, err, want)
		}
	}
	readExact(target, contents)
	sentinel := []byte("unrelated file")
	if err := os.WriteFile(target, sentinel, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SaveInbox(ctx, state, receipt.Key, target, &receipt); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("wanted destination collision, got %v", err)
	}
	readExact(target, sentinel)
	readExact(source, contents)
	if err := os.WriteFile(source, make([]byte, len(contents)), 0600); err != nil {
		t.Fatal(err)
	}
	corruptTarget := filepath.Join(state, "corrupt copy")
	if _, _, err := SaveInbox(ctx, state, receipt.Key, corruptTarget, &receipt); err == nil || !strings.Contains(err.Error(), "failed verification") {
		t.Fatalf("wanted integrity error, got %v", err)
	}
	if _, err := os.Lstat(corruptTarget); !os.IsNotExist(err) {
		t.Fatalf("integrity failure produced output: %v", err)
	}
	if staged, err := filepath.Glob(filepath.Join(state, ".device-share-*")); err != nil || len(staged) != 0 {
		t.Fatalf("staging leftovers %v: %v", staged, err)
	}
}
