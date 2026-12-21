//go:build linux && !android

package core

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGuardedCreatePairedReceiver(t *testing.T) {
	probeRoot, err := openGuardedCreateDir(canonicalTempDir(t))
	if err != nil {
		t.Skipf("Linux reviewed create requires openat2: %v", err)
	}
	probeStage, err := stageGuardedCreate(probeRoot)
	if err != nil {
		probeRoot.Close()
		t.Skipf("Linux reviewed create requires O_TMPFILE: %v", err)
	}
	err = linkGuardedCreate(probeStage, probeRoot, "probe")
	probeStage.Close()
	probeRoot.Close()
	if err != nil {
		t.Skipf("Linux reviewed create requires anonymous link publication: %v", err)
	}

	a, b := startDaemonPair(t)
	dst := canonicalTempDir(t)
	grant := addGrant(t, b, SyncGrant{Name: "reviewed", Peer: "A", Root: dst})
	cert, err := identity(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	client, transport := (&daemon{cert: cert}).clipboardPeerClient(b.status.Fingerprint)
	defer transport.CloseIdleConnections()
	call := func(method, path, raw, token string, status int) []byte {
		t.Helper()
		req, err := http.NewRequest(method, peerURL(b.status.Address, path), strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set(syncCreateTokenHeader, token)
		}
		w, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Body.Close()
		body, err := io.ReadAll(io.LimitReader(w.Body, 4096))
		if err != nil || w.StatusCode != status {
			t.Fatalf("status %v, want %v: %s (%v)", w.StatusCode, status, body, err)
		}
		return body
	}
	selection := func(name, payload string) syncCreateSelection {
		return syncCreateSelection{Grant: grant.Name, Revision: grant.Revision, Name: name, Size: int64(len(payload)), SHA256: fingerprint([]byte(payload))}
	}
	prepare := func(q syncCreateSelection) string {
		t.Helper()
		raw, _ := json.Marshal(q)
		body := call(http.MethodPost, peerSyncPrepareCreatePath, string(raw), "", http.StatusOK)
		var result syncCreateReceipt
		if err := json.Unmarshal(body, &result); err != nil || q != result.syncCreateSelection ||
			!validReceivingFingerprint(result.Token) || !result.ExpiresAt.After(time.Now()) ||
			result.ExpiresAt.After(time.Now().Add(guardedCreateTTL)) {
			t.Fatal("invalid prepare receipt")
		}
		return result.Token
	}
	apply := func(token, data string, status int) {
		t.Helper()
		got := call(http.MethodPut, peerSyncApplyCreatePath, data, token, status)
		if status == http.StatusCreated && !bytes.Equal(bytes.TrimSpace(got), []byte(`{"created":true}`)) {
			t.Fatal("invalid apply receipt")
		}
	}
	frozen := "exact reviewed bytes"
	token := prepare(selection("reviewed.txt", frozen))
	if list, err := os.ReadDir(dst); err != nil || len(list) != 0 {
		t.Fatalf("prepare changed receiving directory: %v %v", list, err)
	}
	apply(token, frozen, http.StatusCreated)
	apply(token, frozen, http.StatusConflict)
	if got, err := os.ReadFile(filepath.Join(dst, "reviewed.txt")); err != nil || string(got) != frozen {
		t.Fatalf("wrong published file: %q %v", got, err)
	}
	apply(prepare(selection("empty.txt", "")), "", http.StatusCreated)
	mismatch := prepare(selection("mismatch.txt", "yes"))
	apply(mismatch, "not", http.StatusUnprocessableEntity)
	apply(mismatch, "yes", http.StatusConflict)
	collision := prepare(selection("collision.txt", "new"))
	mustWriteFile(t, filepath.Join(dst, "collision.txt"), "existing")
	apply(collision, "new", http.StatusConflict)
	if got, err := os.ReadFile(filepath.Join(dst, "collision.txt")); err != nil || string(got) != "existing" {
		t.Fatalf("Apply changed existing file: %q %v", got, err)
	}
	raw, _ := json.Marshal(selection("collision.txt", "new"))
	call(http.MethodPost, peerSyncPrepareCreatePath, string(raw), "", http.StatusConflict)
	wrongSize := prepare(selection("wrong-size.txt", "target"))
	apply(wrongSize, "short", http.StatusBadRequest)
	apply(wrongSize, "target", http.StatusConflict)
	replacedRoot := prepare(selection("moved-root.txt", frozen))
	if err := os.Rename(dst, dst+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	apply(replacedRoot, frozen, http.StatusConflict)
	if list, err := os.ReadDir(dst); err != nil || len(list) != 0 {
		t.Fatalf("replacement root received a file: %v %v", list, err)
	}
	if list, err := os.ReadDir(dst + ".moved"); err != nil || len(list) != 3 {
		t.Fatalf("displaced root received a file: %v %v", list, err)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dst+".moved", dst); err != nil {
		t.Fatal(err)
	}
	stale := prepare(selection("stale.txt", frozen))
	addGrant(t, b, SyncGrant{Name: grant.Name, Peer: grant.Peer, Root: canonicalTempDir(t)})
	apply(stale, frozen, http.StatusConflict)
	for _, name := range []string{"stale.txt", "mismatch.txt"} {
		if _, err := os.Lstat(filepath.Join(dst, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected publication %s: %v", name, err)
		}
	}
	entries, err := os.ReadDir(dst)
	if err != nil || len(entries) != 3 {
		t.Fatalf("unexpected file or staging leftover: %v %v", entries, err)
	}
}

func TestGuardedCreateRecordsBoundAndExpire(t *testing.T) {
	var state syncCreateRecords
	t.Cleanup(state.close)
	expiry := time.Now().UTC().Add(time.Minute)
	a := func() *syncCreateRecord {
		f, err := os.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return &syncCreateRecord{pin: "test pin", dir: f, expires: expiry}
	}
	first := a()
	token, ok := state.add(first)
	if !ok || state.take(token, "wrong peer", time.Now()) != nil || state.take(token, first.pin, expiry) != nil {
		t.Fatal("token accepted for wrong peer or after expiry")
	}
	if (&syncCreateRecords{}).take(token, first.pin, expiry.Add(-time.Second)) != nil {
		t.Fatal("fresh daemon state accepted a previous token")
	}
	if state.take(token, first.pin, expiry.Add(-time.Second)) != first {
		t.Fatal("valid peer could not consume unused record")
	}
	defer state.done(first)
	for i := 1; i < guardedCreateActiveLimit; i++ {
		if _, ok := state.add(a()); !ok {
			t.Fatalf("record %d rejected prematurely", i)
		}
	}
	extra := a()
	defer extra.dir.Close()
	if _, ok := state.add(extra); ok {
		t.Fatal("in-flight upload was not included in active-record cap")
	}
}

func TestGuardedCreateStrictPrepareSelection(t *testing.T) {
	revision := strings.Repeat("a", 64)
	sha := strings.Repeat("b", 64)
	raw, err := json.Marshal(syncCreateSelection{Grant: "docs", Revision: revision, Name: "test.txt", SHA256: sha})
	if err != nil {
		t.Fatal(err)
	}
	valid := string(raw)
	if _, ok := parseSyncCreateSelection(strings.NewReader(valid)); !ok {
		t.Fatal("valid empty-file selection refused")
	}
	for _, bad := range []string{
		strings.Replace(valid, `"size_bytes":0`, `"size_bytes":null`, 1),
		strings.Replace(valid, `"size_bytes":0`, `"size_bytes":16777217`, 1),
		strings.Replace(valid, `"grant":"docs"`, `"grant":"docs","grant":"docs"`, 1),
		strings.Replace(valid, `"test.txt"`, `"nested/test.txt"`, 1),
		valid + `{}`,
	} {
		if _, ok := parseSyncCreateSelection(strings.NewReader(bad)); ok {
			t.Fatalf("accepted malformed guarded create selection: %s", bad)
		}
	}
}
