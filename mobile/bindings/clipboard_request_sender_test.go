package bindings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAndroidSenderExactFileApproval(t *testing.T) {
	root := t.TempDir()
	// Exercise legitimate ancestor aliases even on hosts where TempDir is
	// already canonical; Windows may not allow making symlinks in CI.
	alias := filepath.Join(t.TempDir(), "private-root")
	if os.Symlink(root, alias) == nil {
		root = alias
	}
	left := Start(filepath.Join(root, "engine"), "127.0.0.1:0", "android")
	defer left.Stop()
	right := Start(t.TempDir(), "127.0.0.1:0", "desktop")
	defer right.Stop()
	l, r := awaitStatus(t, left), awaitStatus(t, right)
	for _, v := range []struct {
		s *Session
		p map[string]string
	}{{left, r}, {right, l}} {
		raw, _ := json.Marshal(map[string]any{"name": v.p["name"], "address": v.p["address"], "fingerprint": v.p["fingerprint"], "permissions": map[string]bool{"clipboard": true, "files": true}})
		if _, e := v.s.Call("POST", "peers", string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	payload := []byte("hello")
	if _, e := left.OfferFileReference("desktop", r["fingerprint"], "report.pdf", int64(len(payload))); e != nil {
		t.Fatal(e)
	}
	review, e := right.PullFileReference("android", l["fingerprint"])
	if e != nil {
		t.Fatal(e)
	}
	if e = right.NotifyFileReference(review, "android", l["fingerprint"], review.Digest()); e != nil {
		t.Fatal(e)
	}
	raw, e := left.ClipboardFileRequests()
	var rows []senderNotice
	if e != nil || json.Unmarshal([]byte(raw), &rows) != nil || len(rows) != 1 {
		t.Fatal("notice unavailable", e)
	}
	n := rows[0]
	if n.Fingerprint != r["fingerprint"] {
		t.Fatal("pin mismatch")
	}
	outside := filepath.Join(root, "report.pdf")
	if e = os.WriteFile(outside, payload, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = left.PrepareFileRequest(n.ID, n.Peer, n.Fingerprint, n.FileRef.Name, n.FileRef.SizeBytes, outside); e == nil {
		t.Fatal("outside spool accepted")
	}
	path := filepath.Join(root, "outbox", "reference-00000000-0000-4000-8000-000000000000", "report.pdf")
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, payload, 0600); e != nil {
		t.Fatal(e)
	}
	redirect := filepath.Join(root, "outbox", "reference-11111111-1111-4111-8111-111111111111")
	if e = os.Symlink(filepath.Dir(path), redirect); e == nil {
		if _, e = left.PrepareFileRequest(n.ID, n.Peer, n.Fingerprint, n.FileRef.Name, n.FileRef.SizeBytes, filepath.Join(redirect, "report.pdf")); e == nil {
			t.Fatal("redirected path beneath outbox accepted")
		}
	}
	if _, e = left.PrepareFileRequest(n.ID, n.Peer, strings.Repeat("a", 64), n.FileRef.Name, n.FileRef.SizeBytes, path); e == nil {
		t.Fatal("wrong pin approved")
	}
	prep := func() *ReviewedRequestFile {
		t.Helper()
		reviewed, e := left.PrepareFileRequest(n.ID, n.Peer, n.Fingerprint, n.FileRef.Name, n.FileRef.SizeBytes, path)
		if e != nil || reviewed.Size() != int64(len(payload)) {
			t.Fatal("review failed", e)
		}
		return reviewed
	}
	assertNoQueue := func() {
		t.Helper()
		raw, e := left.Call("GET", "queue", "")
		if e != nil || strings.Contains(raw, "report.pdf") {
			t.Fatal("review unexpectedly queued file", e)
		}
	}
	assertNoQueue()
	cancelled := prep()
	cancelled.Discard()
	if _, e = left.ApproveFileRequest(cancelled, cancelled.Digest()); e == nil {
		t.Fatal("cancelled review approved")
	}
	assertNoQueue()
	changed := prep()
	info, _ := os.Stat(path)
	if e = os.WriteFile(path, []byte("world"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(path, info.ModTime(), info.ModTime()); e != nil {
		t.Fatal(e)
	}
	if _, e = left.ApproveFileRequest(changed, changed.Digest()); e == nil {
		t.Fatal("same-size same-mtime mutation approved")
	}
	assertNoQueue()
	if e = os.WriteFile(path, payload, 0600); e != nil {
		t.Fatal(e)
	}
	reviewed := prep()
	if _, e = left.ApproveFileRequest(reviewed, strings.Repeat("a", 64)); e == nil {
		t.Fatal("wrong digest approved")
	}
	queued, e := left.ApproveFileRequest(reviewed, reviewed.Digest())
	if e != nil || len(queued) != 64 {
		t.Fatal("approval failed", e)
	}
	if _, e = left.ApproveFileRequest(reviewed, reviewed.Digest()); e == nil {
		t.Fatal("notice replayed")
	}
}
