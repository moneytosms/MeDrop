package bindings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/client"
)

func TestAndroidInboxArchiveRestorePaired(t *testing.T) {
	left := Start(t.TempDir(), "127.0.0.1:0", "left")
	defer left.Stop()
	right := Start(t.TempDir(), "127.0.0.1:0", "right")
	defer right.Stop()
	l, r := awaitStatus(t, left), awaitStatus(t, right)
	for _, v := range []struct {
		s *Session
		p map[string]string
	}{{left, r}, {right, l}} {
		raw, _ := json.Marshal(map[string]any{"name": v.p["name"], "address": v.p["address"], "fingerprint": v.p["fingerprint"], "permissions": map[string]bool{"files": true}})
		if _, e := v.s.Call("POST", "peers", string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	file := filepath.Join(t.TempDir(), "report.txt")
	if e := os.WriteFile(file, []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	body, _ := json.Marshal(map[string]any{"peer": "right", "target_fingerprint": r["fingerprint"], "paths": []string{file}})
	if _, e := left.Call("POST", "send", string(body)); e != nil {
		t.Fatal(e)
	}
	var items []struct {
		Key          string `json:"transfer_key"`
		Digest, Path string
	}
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		raw, e := right.Call("GET", "inbox", "")
		if e == nil && json.Unmarshal([]byte(raw), &items) == nil && len(items) == 1 {
			break
		}
	}
	if len(items) != 1 {
		t.Fatal("receipt missing")
	}
	item := items[0]
	if ok, e := right.DismissInbox(item.Key, item.Digest); !ok || e != nil {
		t.Fatal("archive failed", e)
	}
	raw, e := right.ArchivedInbox()
	var archive []client.ArchivedInboxReceipt
	if e != nil || json.Unmarshal([]byte(raw), &archive) != nil || len(archive) != 1 || archive[0].Key != item.Key || strings.Contains(raw, `"path"`) {
		t.Fatal("archive metadata failed", e)
	}
	if ok, e := right.RestoreArchivedInbox(item.Key, strings.Repeat("a", 64)); ok || e == nil {
		t.Fatal("wrong digest restored")
	}
	// Restore is a visibility operation even if unrelated local bytes changed.
	path := filepath.Join(right.state, item.Path)
	if e = os.WriteFile(path, []byte("unrelated replacement"), 0600); e != nil {
		t.Fatal(e)
	}
	if ok, e := right.RestoreArchivedInbox(item.Key, item.Digest); !ok || e != nil {
		t.Fatal("restore failed", e)
	}
	if ok, e := right.RestoreArchivedInbox(item.Key, item.Digest); ok || e == nil {
		t.Fatal("stale restore confirmed")
	}
	raw, e = right.ArchivedInbox()
	if e != nil || raw != "[]" {
		t.Fatal("archive still contains restored item", raw, e)
	}
	raw, e = right.Call("GET", "inbox", "")
	if e != nil || !strings.Contains(raw, item.Key) {
		t.Fatal("restore did not reveal receipt")
	}
	got, e := os.ReadFile(path)
	if e != nil || string(got) != "unrelated replacement" {
		t.Fatal("restore modified bytes")
	}
}
