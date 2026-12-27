package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	// Longer than profileRefreshInterval, so a fetch made just before a change can repeat.
	for deadline := time.Now().Add(2*profileRefreshInterval + 5*time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

func controlJSON[T any](t *testing.T, d *testDaemon, path string) T {
	t.Helper()
	var v T
	code, raw := callControl(d, "GET", path, nil)
	if code != 200 || json.Unmarshal(raw, &v) != nil {
		t.Fatalf("%s: %d %s", path, code, raw)
	}
	return v
}

func sendFolder(t *testing.T, a *testDaemon, files int) {
	t.Helper()
	src := canonicalTempDir(t)
	for i := range files {
		if err := os.WriteFile(filepath.Join(src, fmt.Sprintf("%02d.txt", i)), []byte("hello"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	post(t, a, "/v1/send", map[string]any{"peer": "B", "kind": "file", "paths": []string{src}}, 202)
}

func TestOneAcceptCoversTheWholeTransfer(t *testing.T) {
	a, b := startDaemonPair(t)
	post(t, b, "/v1/config", map[string]any{"receiving": map[string]bool{"require_approval": true}}, 200)
	sendFolder(t, a, 12)
	waitFor(t, "a request", func() bool { return len(controlJSON[[]incomingNotice](t, b, "/v1/incoming")) > 0 })
	rows := controlJSON[[]incomingNotice](t, b, "/v1/incoming")
	if len(rows) != 1 || rows[0].Files != 12 || rows[0].Bytes != 60 {
		t.Fatalf("want one request for the transfer, got %+v", rows)
	}
	waitFor(t, "the sender to wait", func() bool {
		q := controlJSON[[]Job](t, a, "/v1/queue")
		return q[0].Status == "queued" && q[0].Error != ""
	})
	if q := controlJSON[[]Job](t, a, "/v1/queue"); q[0].Attempts != 0 {
		t.Fatal("waiting for a person used up an attempt")
	}
	post(t, b, "/v1/incoming/decision", map[string]string{"id": rows[0].ID, "action": "approve"}, 200)
	waitFor(t, "completion", func() bool { return controlJSON[[]Job](t, a, "/v1/queue")[0].Status == "complete" })
	if got := len(controlJSON[[]Item](t, b, "/v1/inbox")); got != 12 {
		t.Fatalf("received %d of 12", got)
	}
	// The next transfer is a new question.
	sendFolder(t, a, 2)
	waitFor(t, "a second request", func() bool { return len(controlJSON[[]incomingNotice](t, b, "/v1/incoming")) == 1 })
}

func TestDeclineEndsTheTransfer(t *testing.T) {
	a, b := startDaemonPair(t)
	post(t, b, "/v1/config", map[string]any{"receiving": map[string]bool{"require_approval": true}}, 200)
	sendFolder(t, a, 3)
	waitFor(t, "a request", func() bool { return len(controlJSON[[]incomingNotice](t, b, "/v1/incoming")) == 1 })
	post(t, b, "/v1/incoming/decision", map[string]string{"id": controlJSON[[]incomingNotice](t, b, "/v1/incoming")[0].ID, "action": "decline"}, 200)
	waitFor(t, "the sender to stop", func() bool { return controlJSON[[]Job](t, a, "/v1/queue")[0].Status == "failed" })
	if q := controlJSON[[]Job](t, a, "/v1/queue"); q[0].Error != "declined" {
		t.Fatalf("sender was not told: %+v", q[0])
	}
}

func TestGrantAdmitsOnlyWhatWasShown(t *testing.T) {
	now := time.Now()
	g := incomingGrant{files: 2, bytes: 10, admitted: map[string]int64{"a": 4}, used: 4, expires: now.Add(time.Minute)}
	n := func(key string, size int64, files int, bytes int64) incomingNotice {
		return incomingNotice{TransferKey: key, Size: size, Files: files, Bytes: bytes}
	}
	if g.admit(n("b", 7, 2, 10), now) {
		t.Fatal("admitted more bytes than shown")
	}
	if g.admit(n("b", 6, 3, 10), now) {
		t.Fatal("admitted a transfer described differently")
	}
	if !g.admit(n("b", 6, 2, 10), now) || !g.admit(n("b", 6, 2, 10), now) {
		t.Fatal("refused a shown file or its retry")
	}
	if g.admit(n("c", 0, 2, 10), now) {
		t.Fatal("admitted more files than shown")
	}
	if g.admit(n("b", 6, 2, 10), now.Add(2*incomingApprovalTTL)) {
		t.Fatal("admitted after expiry")
	}
}

func TestIncomingGrantIsPinnedToOneJobAndIdentity(t *testing.T) {
	fp, otherFP := strings.Repeat("a", 64), strings.Repeat("b", 64)
	jobID := strings.Repeat("c", 64)
	grantKey := fp + "-" + jobID
	grant := &incomingGrant{files: 2, bytes: 10, admitted: map[string]int64{grantKey + "-0": 4}, used: 4, expires: time.Now().Add(time.Minute)}
	d := &daemon{incomingGrants: map[string]*incomingGrant{grantKey: grant}, data: db{
		Peers: map[string]Peer{
			"sender": {Name: "sender", Fingerprint: fp},
			"other":  {Name: "other", Fingerprint: otherFP},
		},
		Config: DaemonConfig{Receiving: ReceivingSettings{RequireApproval: true}},
	}}
	settings := d.receiveSettingsLocked("sender", fp)
	request := httptest.NewRequest(http.MethodHead, "/peer/v1/fixture", nil)
	makeNotice := func(peer, fingerprint, job string, index int, size int64) incomingNotice {
		return incomingNotice{Peer: peer, Fingerprint: fingerprint, TransferKey: fingerprint + "-" + job + "-" + fmt.Sprint(index), Name: "file.txt", Kind: "file", Size: size, Files: 2, Bytes: 10}
	}
	if _, ok := d.incomingGateLocked(httptest.NewRecorder(), request, makeNotice("sender", fp, jobID, 1, 6), settings); !ok {
		t.Fatal("grant refused the remaining shown file")
	}
	if _, ok := d.incomingGateLocked(httptest.NewRecorder(), request, makeNotice("sender", fp, jobID, 2, 0), settings); ok {
		t.Fatal("grant admitted another file after the shown count")
	}
	for _, notice := range []incomingNotice{
		makeNotice("sender", fp, strings.Repeat("d", 64), 1, 6),
		makeNotice("other", otherFP, jobID, 1, 6),
	} {
		w := httptest.NewRecorder()
		if _, ok := d.incomingGateLocked(w, request, notice, d.receiveSettingsLocked(notice.Peer, notice.Fingerprint)); ok || w.Code != http.StatusTooEarly {
			t.Fatalf("grant crossed a job or identity boundary: status=%d ok=%v", w.Code, ok)
		}
	}
}
