package core

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSyncCreateBatchStopsAfterCollisionOnPairedLinux(t *testing.T) {
	dir, err := openGuardedCreateDir(canonicalTempDir(t))
	if err != nil {
		t.Skipf("anchored root unavailable: %v", err)
	}
	f, err := stageGuardedCreate(dir)
	if err == nil {
		err = linkGuardedCreate(f, dir, "probe")
		f.Close()
	}
	dir.Close()
	if err != nil {
		t.Skipf("anonymous no-replace create unavailable: %v", err)
	}
	a, b := startDaemonPair(t)
	dst := canonicalTempDir(t)
	g := addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst})
	cert, err := identity(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	c, tr := (&daemon{cert: cert}).clipboardPeerClient(b.status.Fingerprint)
	defer tr.CloseIdleConnections()
	call := func(method, route, body, token string, index, want int) []byte {
		t.Helper()
		r, e := http.NewRequest(method, peerURL(b.status.Address, route), strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		if token != "" {
			r.Header.Set(syncCreateTokenHeader, token)
			r.Header.Set(syncCreateBatchIndexHeader, strconv.Itoa(index))
		}
		res, e := c.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		out, e := io.ReadAll(io.LimitReader(res.Body, 8<<10))
		if e != nil || res.StatusCode != want {
			t.Fatalf("got %d want %d: %s (%v)", res.StatusCode, want, out, e)
		}
		return out
	}
	body := "reviewed"
	n := int64(len(body))
	q := syncCreateBatchSelection{Grant: g.Name, Revision: g.Revision}
	for _, name := range []string{"first.txt", "second.txt", "third.txt"} {
		q.Items = append(q.Items, syncCreateBatchItem{Name: name, Size: &n, SHA256: fingerprint([]byte(body))})
	}
	prepare := func() syncCreateBatchOffer {
		raw, _ := json.Marshal(q)
		var p syncCreateBatchOffer
		if json.Unmarshal(call(http.MethodPost, peerSyncPrepareBatchPath, string(raw), "", 0, 200), &p) != nil ||
			!validReceivingFingerprint(p.Token) || len(p.ResultIDs) != 3 {
			t.Fatal("invalid prepare response")
		}
		for _, id := range p.ResultIDs {
			if !validSyncCreateResultID(id) {
				t.Fatal("invalid result ID")
			}
		}
		return p
	}
	bypass := prepare()
	call(http.MethodPut, peerSyncApplyBatchPath, body, bypass.Token, 1, 409)
	call(http.MethodPut, peerSyncApplyBatchPath, body, bypass.Token, 0, 409)
	plan := prepare()
	list, err := os.ReadDir(dst)
	if err != nil || len(list) != 0 {
		t.Fatalf("prepare or skipped index wrote files: %v %v", list, err)
	}
	call(http.MethodPut, peerSyncApplyBatchPath, body, plan.Token, 0, 201)
	second := filepath.Join(dst, "second.txt")
	mustWriteFile(t, second, "already present")
	call(http.MethodPut, peerSyncApplyBatchPath, body, plan.Token, 1, 409)
	call(http.MethodPut, peerSyncApplyBatchPath, body, plan.Token, 2, 409)
	first := filepath.Join(dst, "first.txt")
	if got, err := os.ReadFile(first); err != nil || string(got) != body {
		t.Fatalf("first result corrupted: %q %v", got, err)
	}
	if got, err := os.ReadFile(second); err != nil || string(got) != "already present" {
		t.Fatalf("second file overwritten: %q %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "third.txt")); !os.IsNotExist(err) {
		t.Fatalf("suffix published: %v", err)
	}

	// An independent batch can run every item in serial, and each confirmed
	// index has its own ordinary read-only historical receipt.
	for i := range q.Items {
		q.Items[i].Name = "all-" + strconv.Itoa(i) + ".txt"
	}
	all := prepare()
	for i, item := range q.Items {
		call(http.MethodPut, peerSyncApplyBatchPath, body, all.Token, i, 201)
		if got, err := os.ReadFile(filepath.Join(dst, item.Name)); err != nil || string(got) != body {
			t.Fatalf("batch item %d wrong: %q %v", i, got, err)
		}
	}
	call(http.MethodPut, peerSyncApplyBatchPath, body, all.Token, 2, 409)

}

func TestSyncCreateBatchStrictBounds(t *testing.T) {
	rev := strings.Repeat("a", 64)
	n := int64(0)
	q := syncCreateBatchSelection{Grant: "docs", Revision: rev, Items: []syncCreateBatchItem{
		{Name: "one", Size: &n, SHA256: rev}, {Name: "two", Size: &n, SHA256: rev}}}
	encode := func() string { raw, _ := json.Marshal(q); return string(raw) }
	if _, ok := parseSyncCreateBatch(strings.NewReader(encode())); !ok {
		t.Fatal("valid batch rejected")
	}
	for _, bad := range []string{
		strings.Replace(encode(), `"two"`, `"ONE"`, 1),
		strings.Replace(encode(), `"two"`, `"nested/two"`, 1),
		strings.Replace(encode(), `"size_bytes":0`, `"size_bytes":null`, 1),
		strings.Replace(encode(), `"size_bytes":0`, `"size_bytes":0,"size_bytes":0`, 1),
	} {
		if _, ok := parseSyncCreateBatch(strings.NewReader(bad)); ok {
			t.Fatal("unsafe batch accepted")
		}
	}
	n = syncCreateMaxBytes/2 + 1
	if _, ok := parseSyncCreateBatch(strings.NewReader(encode())); ok {
		t.Fatal("aggregate size accepted")
	}
}

func TestCreateBatchPeerDismissRequiresOwnerAndIdle(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	token, owner, stranger := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	p := &syncCreateBatch{offer: syncCreateBatchOffer{Token: token, Expiry: time.Now().Add(time.Minute), syncCreateBatchSelection: syncCreateBatchSelection{Items: make([]syncCreateBatchItem, 2)}}, pin: owner, dir: dir}
	var plans syncCreateBatches
	defer plans.close()
	if !plans.add(p) {
		t.Fatal("add failed")
	}
	plans.cancelIdle(token, stranger)
	if got := plans.claim(token, owner, 0); got != p {
		t.Fatal("wrong pin dismissed ticket")
	}
	plans.cancelIdle(token, owner)
	if _, err := dir.Stat(); err != nil {
		t.Fatal("active descriptor closed", err)
	}
	plans.finish(p, true)
	plans.cancelIdle(token, owner)
	if _, err := dir.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("idle descriptor not closed", err)
	}
	if got := plans.claim(token, owner, 1); got != nil {
		t.Fatal("dismissed suffix claim succeeded")
	}
}
