package bindings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"deviceshare/internal/client"
)

func TestAndroidMultiSendReviewedPeers(t *testing.T) {
	root := t.TempDir()
	sender := Start(filepath.Join(root, "engine"), "127.0.0.1:0", "android")
	defer sender.Stop()
	one := Start(t.TempDir(), "127.0.0.1:0", "one")
	defer one.Stop()
	two := Start(t.TempDir(), "127.0.0.1:0", "two")
	defer two.Stop()
	l, a, b := awaitStatus(t, sender), awaitStatus(t, one), awaitStatus(t, two)
	for _, v := range []struct {
		s *Session
		p map[string]string
	}{{sender, a}, {sender, b}, {one, l}, {two, l}} {
		raw, _ := json.Marshal(map[string]any{"name": v.p["name"], "address": v.p["address"], "fingerprint": v.p["fingerprint"], "permissions": map[string]bool{"files": true}})
		if _, e := v.s.Call("POST", "peers", string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	raw, e := sender.ListMultiSendPeers()
	var peers []client.ReviewedGroupMember
	if e != nil || json.Unmarshal([]byte(raw), &peers) != nil || len(peers) != 2 {
		t.Fatal("paired list failed", e)
	}
	body := raw
	payload := []byte("single staged file")
	outside := filepath.Join(root, "shared.txt")
	if e = os.WriteFile(outside, payload, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = sender.QueueMultiSendFile(outside, int64(len(payload)), body); e == nil {
		t.Fatal("outside spool accepted")
	}
	path := filepath.Join(root, "outbox", "fanout-00000000-0000-4000-8000-000000000000", "shared.txt")
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, payload, 0600); e != nil {
		t.Fatal(e)
	}
	bad := append([]client.ReviewedGroupMember(nil), peers...)
	bad[0].Fingerprint = strings.Repeat("a", 64)
	badRaw, _ := json.Marshal(bad)
	result, e := sender.QueueMultiSendFile(path, int64(len(payload)), string(badRaw))
	var stale client.ReviewedGroupQueueResult
	if e != nil || json.Unmarshal([]byte(result), &stale) != nil || stale.Preflight != "stale" {
		t.Fatal("wrong pin did not reject", e, result)
	}
	for _, r := range stale.Receipts {
		if r.State != client.GroupQueueNotAttempted {
			t.Fatal("stale queue attempt")
		}
	}
	queue, e := sender.Call("GET", "queue", "")
	if e != nil || strings.Contains(queue, "shared.txt") {
		t.Fatal("stale selection queued")
	}
	result, e = sender.QueueMultiSendFile(path, int64(len(payload)), body)
	var confirmed client.ReviewedGroupQueueResult
	if e != nil || json.Unmarshal([]byte(result), &confirmed) != nil || confirmed.Preflight != "matched" || len(confirmed.Receipts) != 2 {
		t.Fatal("queue failed", e, result)
	}
	for _, r := range confirmed.Receipts {
		if r.State != client.GroupQueueConfirmed || len(r.JobID) != 64 {
			t.Fatal("not confirmed", r)
		}
	}
	if _, e = os.Stat(path); e != nil {
		t.Fatal("source copy removed prematurely", e)
	}
}
