package core

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInboxArchiveRestoresOnlyReceipt(t *testing.T) {
	a, b := startDaemonPair(t)
	file := filepath.Join(t.TempDir(), "original.txt")
	mustWriteFile(t, file, "original")
	post(t, a, "/v1/send", map[string]any{"peer": "B", "paths": []string{file}}, 202)
	var items []Item
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		code, raw := callControl(b, "GET", "/v1/inbox", nil)
		if code == 200 && json.Unmarshal(raw, &items) == nil && len(items) == 1 {
			break
		}
	}
	if len(items) != 1 {
		t.Fatal("receipt missing")
	}
	item := items[0]
	request := map[string]string{"transfer_key": item.TransferKey, "expected_digest": item.Digest}
	body, _ := json.Marshal(request)
	post(t, b, "/v1/inbox/dismiss", request, 200)
	code, raw := callControl(b, "GET", "/v1/inbox/archived", nil)
	var archived []archivedInboxReceipt
	if code != 200 || json.Unmarshal(raw, &archived) != nil || len(archived) != 1 || archived[0].Key != item.TransferKey || archived[0].Digest != item.Digest || strings.Contains(string(raw), `"path"`) {
		t.Fatalf("archive %d %s", code, raw)
	}
	unauthorized := *b
	unauthorized.token = "incorrect"
	if code, _ := callControl(&unauthorized, "GET", "/v1/inbox/archived", nil); code != 401 && code != 403 {
		t.Fatal("archive not authenticated")
	}
	if code, _ := callControl(&unauthorized, "POST", "/v1/inbox/restore", body); code != 401 && code != 403 {
		t.Fatal("restore not authenticated")
	}
	if code, _ := callControl(b, "GET", "/v1/inbox/archived?path=ignored", nil); code != 400 {
		t.Fatal("query accepted")
	}
	post(t, b, "/v1/inbox/restore", map[string]string{"transfer_key": item.TransferKey, "expected_digest": strings.Repeat("f", 64)}, 409)
	if code, _ := callControl(b, "POST", "/v1/inbox/restore", append(body, []byte("{}")...)); code != 400 {
		t.Fatal("trailing request accepted")
	}
	// Simulate an unrelated replacement in our test-owned temporary saved
	// path. Restoring metadata must not read, unlink or modify that file.
	path := filepath.Join(b.dir, item.Path)
	mustWriteFile(t, path, "unrelated replacement")
	for range 2 {
		code, raw := callControl(b, "POST", "/v1/inbox/restore", body)
		if code != 200 || strings.TrimSpace(string(raw)) != `{"restored":true}` {
			t.Fatalf("restore %d %s", code, raw)
		}
	}
	code, raw = callControl(b, "GET", "/v1/inbox/archived", nil)
	if code != 200 || strings.TrimSpace(string(raw)) != "[]" {
		t.Fatalf("archive not empty: %d %s", code, raw)
	}
	code, raw = callControl(b, "GET", "/v1/inbox", nil)
	if code != 200 || json.Unmarshal(raw, &items) != nil || len(items) != 1 || items[0] != item {
		t.Fatalf("restored receipt changed: %d %s", code, raw)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "unrelated replacement" {
		t.Fatalf("replacement altered %v", err)
	}
	store, err := openStore(b.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := store.load()
	if err != nil || len(db.Inbox) != 1 || db.Inbox[0] != item {
		t.Fatal("restoration did not retain exact durable ledger")
	}
	post(t, b, "/v1/inbox/dismiss", request, http.StatusOK)
}
