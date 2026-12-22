package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"deviceshare/internal/routepolicy"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testDaemon struct {
	dir    string
	addr   string
	token  string
	status Peer
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	c, err := filepath.EvalSymlinks(d)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func startDaemonPair(t *testing.T) (*testDaemon, *testDaemon) {
	t.Helper()
	return startDaemonPairWithPolicy(t, routepolicy.Policy{})
}

func startDaemonPairWithPolicy(t *testing.T, policy routepolicy.Policy) (*testDaemon, *testDaemon) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dirs := []string{t.TempDir(), t.TempDir()}
	// A cold SQLite startup can be slower on a loaded cross-platform runner.
	// Use one bounded readiness budget for the pair, and report real early
	// startup failures before cleanup cancels an otherwise healthy daemon.
	names := []string{"A", "B"}
	done := []chan error{make(chan error, 1), make(chan error, 1)}
	exited := make([]bool, len(dirs))
	for i := range dirs {
		go func() {
			if i == 0 {
				done[i] <- RunWithNetworkPolicy(ctx, dirs[i], "127.0.0.1:0", names[i], "", policy)
			} else {
				done[i] <- Run(ctx, dirs[i], "127.0.0.1:0", names[i])
			}
		}()
	}
	t.Cleanup(func() {
		cancel()
		for i := range dirs {
			if exited[i] {
				continue // attach already reported this exact daemon's exit
			}
			select {
			case err := <-done[i]:
				if err != nil {
					t.Errorf("daemon %s exit: %v", names[i], err)
				}
			case <-time.After(8 * time.Second):
				t.Errorf("timed out stopping daemon %s", names[i])
			}
		}
	})
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	attach := func(i int) *testDaemon {
		t.Helper()
		dir := dirs[i]
		for {
			a, ae := os.ReadFile(filepath.Join(dir, "control.addr"))
			tok, te := os.ReadFile(filepath.Join(dir, "control.token"))
			if ae == nil && te == nil {
				return &testDaemon{dir: dir, addr: string(a), token: string(tok)}
			}
			select {
			case err := <-done[i]:
				exited[i] = true
				t.Fatalf("daemon %s exited before publishing control files: %v", names[i], err)
			case <-deadline.C:
				t.Fatalf("daemon %s did not publish control files within the pair startup budget", names[i])
			case <-ticker.C:
			}
		}
	}
	a, b := attach(0), attach(1)
	a.status = getStatus(t, a)
	b.status = getStatus(t, b)
	post(t, a, "/v1/peers", b.status, 200)
	post(t, b, "/v1/peers", a.status, 200)
	return a, b
}

func callControl(d *testDaemon, method, path string, body []byte) (int, []byte) {
	req, err := http.NewRequest(method, "http://"+d.addr+path, bytes.NewReader(body))
	if err != nil {
		return 0, []byte(err.Error())
	}
	req.Header.Set("Authorization", "Bearer "+d.token)
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return 0, []byte(err.Error())
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	return res.StatusCode, out
}

func getStatus(t *testing.T, d *testDaemon) Peer {
	t.Helper()
	code, body := callControl(d, "GET", "/v1/status", nil)
	if code != 200 {
		t.Fatalf("status: %d %s", code, body)
	}
	var p Peer
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func post(t *testing.T, d *testDaemon, path string, v any, want int) []byte {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	code, out := callControl(d, "POST", path, body)
	if code != want {
		t.Fatalf("%s: got %d %s, want %d", path, code, out, want)
	}
	return out
}

func addGrant(t *testing.T, receiver *testDaemon, g SyncGrant) SyncGrant {
	t.Helper()
	out := post(t, receiver, "/v1/sync/grants", g, 200)
	var got SyncGrant
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func runSyncAPI(sender *testDaemon, q SyncRequest) (int, SyncResult, string) {
	body, _ := json.Marshal(q)
	code, out := callControl(sender, "POST", "/v1/sync", body)
	var r SyncResult
	_ = json.Unmarshal(out, &r)
	return code, r, string(out)
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func mustExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("expected %s: %v", path, err)
	}
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be absent, lstat=%v", path, err)
	}
}

func TestNativeSyncDeleteOptInAndDryRun(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	mustWriteFile(t, filepath.Join(src, "keep.txt"), "keep")
	mustWriteFile(t, filepath.Join(src, "gone.txt"), "gone")
	mustWriteFile(t, filepath.Join(src, "dir/sub/drop.txt"), "drop")
	mustWriteFile(t, filepath.Join(src, "dir/keep.txt"), "dirkeep")
	mustWriteFile(t, filepath.Join(dst, "sentinel.txt"), "unrelated")
	mustWriteFile(t, filepath.Join(dst, "dir/other-sentinel.txt"), "unrelated")
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst, AllowDelete: true})
	q := SyncRequest{Peer: "B", Grant: "docs", Source: src, Delete: true}

	// Baseline sync records the manifest but never deletes pre-existing files.
	code, res, raw := runSyncAPI(a, q)
	if code != 200 || len(res.Deleted) != 0 {
		t.Fatalf("baseline: %d %s", code, raw)
	}
	mustExist(t, filepath.Join(dst, "keep.txt"))
	mustExist(t, filepath.Join(dst, "gone.txt"))
	mustExist(t, filepath.Join(dst, "dir/sub/drop.txt"))
	mustExist(t, filepath.Join(dst, "sentinel.txt"))
	mustExist(t, filepath.Join(dst, "dir/other-sentinel.txt"))

	// Remove a source file and a whole nested directory.
	if err := os.Remove(filepath.Join(src, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(src, "dir/sub")); err != nil {
		t.Fatal(err)
	}
	q.DryRun = true
	code, res, raw = runSyncAPI(a, q)
	if code != 200 || len(res.Deleted) != 2 || res.Deleted[0] != "dir/sub/drop.txt" || res.Deleted[1] != "gone.txt" {
		t.Fatalf("dry-run deletion plan: %d %s", code, raw)
	}
	mustExist(t, filepath.Join(dst, "gone.txt"))
	mustExist(t, filepath.Join(dst, "dir/sub/drop.txt"))
	// Dry run must leave the receiver baseline untouched: repeat gives same plan.
	_, res2, _ := runSyncAPI(a, q)
	if len(res2.Deleted) != 2 {
		t.Fatalf("dry run mutated baseline: %+v", res2.Deleted)
	}

	q.DryRun = false
	code, res, raw = runSyncAPI(a, q)
	if code != 200 || len(res.Deleted) != 2 {
		t.Fatalf("apply deletion: %d %s", code, raw)
	}
	mustNotExist(t, filepath.Join(dst, "gone.txt"))
	mustNotExist(t, filepath.Join(dst, "dir/sub/drop.txt"))
	mustNotExist(t, filepath.Join(dst, "dir/sub"))
	mustExist(t, filepath.Join(dst, "dir/keep.txt"))
	mustExist(t, filepath.Join(dst, "dir/other-sentinel.txt"))
	mustExist(t, filepath.Join(dst, "sentinel.txt"))

	// Retrying an already converged delete sync is a no-op.
	code, res, raw = runSyncAPI(a, q)
	if code != 200 || len(res.Deleted) != 0 {
		t.Fatalf("repeat deletion: %d %s", code, raw)
	}
}

func TestNativeSyncDeleteRequiresPermissionAndGrant(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	mustWriteFile(t, filepath.Join(src, "one.txt"), "one")
	mustWriteFile(t, filepath.Join(dst, "sentinel.txt"), "unrelated")
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst})
	q := SyncRequest{Peer: "B", Grant: "docs", Source: src}
	if code, _, raw := runSyncAPI(a, q); code != 200 {
		t.Fatalf("baseline: %d %s", code, raw)
	}
	mustExist(t, filepath.Join(dst, "one.txt"))

	// Without grant authorization, an explicit sender delete is rejected and
	// nothing is removed.
	if err := os.Remove(filepath.Join(src, "one.txt")); err != nil {
		t.Fatal(err)
	}
	q.Delete = true
	if code, _, raw := runSyncAPI(a, q); code != 409 || !strings.Contains(raw, "deletion") {
		t.Fatalf("delete without grant permission: %d %s", code, raw)
	}
	mustExist(t, filepath.Join(dst, "one.txt"))
	mustExist(t, filepath.Join(dst, "sentinel.txt"))

	// Replacing the grant with AllowDelete starts a new revision without a
	// baseline; the first delete-enabled sync records one and removes nothing.
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst, AllowDelete: true})
	if code, res, raw := runSyncAPI(a, q); code != 200 || len(res.Deleted) != 0 {
		t.Fatalf("new revision baseline: %d %s", code, raw)
	}
	mustExist(t, filepath.Join(dst, "one.txt"))

	mustWriteFile(t, filepath.Join(src, "two.txt"), "two")
	if code, _, raw := runSyncAPI(a, q); code != 200 {
		t.Fatalf("record two: %d %s", code, raw)
	}
	if err := os.Remove(filepath.Join(src, "two.txt")); err != nil {
		t.Fatal(err)
	}
	code, res, raw := runSyncAPI(a, q)
	if code != 200 || len(res.Deleted) != 1 || res.Deleted[0] != "two.txt" {
		t.Fatalf("authorized deletion: %d %s", code, raw)
	}
	mustNotExist(t, filepath.Join(dst, "two.txt"))
	mustExist(t, filepath.Join(dst, "sentinel.txt"))

	// Revoking the grant blocks both transfer and deletion.
	mustWriteFile(t, filepath.Join(src, "three.txt"), "three")
	if code, _, raw := runSyncAPI(a, q); code != 200 {
		t.Fatalf("record three: %d %s", code, raw)
	}
	mustExist(t, filepath.Join(dst, "three.txt"))
	if err := os.Remove(filepath.Join(src, "three.txt")); err != nil {
		t.Fatal(err)
	}
	code, _ = callControl(b, "DELETE", "/v1/sync/grants/docs", nil)
	if code != 200 {
		t.Fatalf("revoke grant: %d", code)
	}
	if code, _, raw := runSyncAPI(a, q); code != 409 {
		t.Fatalf("revoked grant accepted deletion: %d %s", code, raw)
	}
	mustExist(t, filepath.Join(dst, "three.txt"))
	mustExist(t, filepath.Join(dst, "sentinel.txt"))
}

func TestNativeSyncDeleteSafety(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst, outside := canonicalTempDir(t), canonicalTempDir(t), canonicalTempDir(t)
	mustWriteFile(t, filepath.Join(src, "target.txt"), "same")
	mustWriteFile(t, filepath.Join(src, "modified.txt"), "v1")
	mustWriteFile(t, filepath.Join(outside, "private.txt"), "same")
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst, AllowDelete: true})
	q := SyncRequest{Peer: "B", Grant: "docs", Source: src, Delete: true}
	if code, _, raw := runSyncAPI(a, q); code != 200 {
		t.Fatalf("baseline: %d %s", code, raw)
	}

	// Replace a synced destination file with a symlink to outside content that
	// happens to have the same digest. Deletion must never follow the link.
	if err := os.Remove(filepath.Join(dst, "target.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "private.txt"), filepath.Join(dst, "target.txt")); err != nil {
		t.Skip(err)
	}
	// A locally modified destination file must not be deleted either.
	if err := os.WriteFile(filepath.Join(dst, "modified.txt"), []byte("local edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(src, "target.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(src, "modified.txt")); err != nil {
		t.Fatal(err)
	}
	code, res, raw := runSyncAPI(a, q)
	if code != 200 || len(res.Deleted) != 0 {
		t.Fatalf("unsafe delete: %d %s", code, raw)
	}
	if got, err := os.ReadFile(filepath.Join(outside, "private.txt")); err != nil || string(got) != "same" {
		t.Fatalf("outside content touched: %q %v", got, err)
	}
	if target, err := os.Readlink(filepath.Join(dst, "target.txt")); err != nil || target != filepath.Join(outside, "private.txt") {
		t.Fatalf("symlink was removed or followed: %q %v", target, err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "modified.txt")); err != nil || string(got) != "local edit" {
		t.Fatalf("locally modified file changed: %q %v", got, err)
	}
}

func TestReceiveSyncManifestValidation(t *testing.T) {
	stateDir, dst := t.TempDir(), canonicalTempDir(t)
	raw := []byte("fixture cert")
	fp := fingerprint(raw)
	makeDaemon := func(g SyncGrant) *daemon {
		return &daemon{
			dir:     stateDir,
			inbound: make(chan struct{}, 4),
			data:    db{Peers: map[string]Peer{"A": {Name: "A", Fingerprint: fp}}, Grants: map[string]SyncGrant{"docs": g}},
		}
	}
	request := func(d *daemon, body string, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://local/peer/v1/sync", strings.NewReader(body))
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: raw}}}
		r.Header.Set("X-Sync-Grant", "docs")
		r.Header.Set("X-Sync-Action", "manifest")
		r.Header.Set("X-Sync-Delete", "1")
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		d.receiveSync(w, r)
		return w
	}
	dig := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	g := SyncGrant{Name: "docs", Peer: "A", Root: dst, Fingerprint: fp, Revision: "rev1", AllowDelete: true}

	// Traversal and hidden or malformed manifest paths are rejected.
	d := makeDaemon(g)
	for _, body := range []string{
		`{"paths":[{"path":"../outside","sha256":"` + dig + `"}]}`,
		`{"paths":[{"path":".hidden","sha256":"` + dig + `"}]}`,
		`{"paths":[{"path":"a\\b","sha256":"` + dig + `"}]}`,
		`{"paths":[{"path":"ok","sha256":"short"}]}`,
		`{"paths":[{"path":"ok","sha256":"` + dig + `"},{"path":"ok","sha256":"` + dig + `"}]}`,
	} {
		if w := request(d, body, nil); w.Code != 400 {
			t.Errorf("accepted unsafe manifest %s: %d %s", body, w.Code, w.Body)
		}
	}

	// Missing explicit delete flag or grant permission is denied.
	if w := request(d, `{"paths":[]}`, map[string]string{"X-Sync-Delete": ""}); w.Code != 400 {
		t.Errorf("missing delete flag accepted: %d", w.Code)
	}
	denied := g
	denied.AllowDelete = false
	if w := request(makeDaemon(denied), `{"paths":[]}`, nil); w.Code != 403 {
		t.Errorf("grant without deletion permission accepted: %d", w.Code)
	}
	unpaired := g
	unpaired.Peer = "unknown"
	if w := request(makeDaemon(unpaired), `{"paths":[]}`, nil); w.Code != 403 {
		t.Errorf("unpaired grant accepted: %d", w.Code)
	}

	// A symlink in the destination is never deleted, even with matching bytes.
	outside := filepath.Join(canonicalTempDir(t), "private.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dst, "link.txt")); err != nil {
		t.Skip(err)
	}
	outDigest, _, err := syncDigest(mustRoot(t, dst), "link.txt")
	if err == nil {
		t.Fatal("syncDigest accepted symlink")
	}
	_ = outDigest
	// Record an old manifest containing the symlink path manually; the stored
	// digest need only be syntactically valid because Lstat rejects the link.
	d = makeDaemon(g)
	if err := d.saveSyncManifest("docs", syncManifestState{Peer: fp, Revision: g.Revision, Paths: map[string]string{"link.txt": dig}}); err != nil {
		t.Fatal(err)
	}
	if w := request(d, `{"paths":[]}`, nil); w.Code != 200 {
		t.Fatalf("manifest with symlink candidate rejected: %d %s", w.Code, w.Body)
	} else {
		var res syncManifestResult
		if e := json.Unmarshal(w.Body.Bytes(), &res); e != nil {
			t.Fatalf("invalid manifest response: %v %s", e, w.Body)
		}
		if len(res.Deleted) != 0 {
			t.Fatalf("symlink reported as deleted: %s", w.Body)
		}
	}
	if _, err := os.Lstat(filepath.Join(dst, "link.txt")); err != nil {
		t.Fatalf("symlink removed: %v", err)
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "secret" {
		t.Fatalf("outside file changed: %q %v", got, err)
	}

	// Corrupt or invalid state fails closed instead of deleting anything.
	statePath := syncManifestPath(d.dir, "docs")
	if err := os.WriteFile(statePath, []byte(`{"peer":"`+fp+`","revision":"rev1","paths":{"../escape":"`+dig+`"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request(d, `{"paths":[]}`, nil); w.Code != 409 {
		t.Fatalf("corrupt state accepted: %d %s", w.Code, w.Body)
	}
	// Dry run reports a planned deletion without mutating files or state.
	if err := os.WriteFile(filepath.Join(dst, "planned.txt"), []byte("planned"), 0600); err != nil {
		t.Fatal(err)
	}
	plannedDigest, _, err := syncDigest(mustRoot(t, dst), "planned.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.saveSyncManifest("docs", syncManifestState{Peer: fp, Revision: g.Revision, Paths: map[string]string{"planned.txt": plannedDigest}}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	w := request(d, `{"paths":[]}`, map[string]string{"X-Sync-Dry-Run": "1"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "planned.txt") {
		t.Fatalf("dry-run plan: %d %s", w.Code, w.Body)
	}
	if _, err := os.Lstat(filepath.Join(dst, "planned.txt")); err != nil {
		t.Fatal("dry run deleted planned file")
	}
	after, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("dry run rewrote manifest state")
	}
}

func sha256Sum(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}

func mustRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func TestNativeSyncPreserveMetadata(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	mt := time.Unix(1700000000, 123456789)
	srcFile := filepath.Join(src, "tool.txt")
	mustWriteFile(t, srcFile, "v1")
	if err := os.Chmod(srcFile, 0751); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(srcFile, mt, mt); err != nil {
		t.Fatal(err)
	}
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst})
	q := SyncRequest{Peer: "B", Grant: "docs", Source: src, PreserveTimes: true, PreserveMode: true}
	if code, _, raw := runSyncAPI(a, q); code != 200 {
		t.Fatalf("sync without metadata grant: %d %s", code, raw)
	}
	dstFile := filepath.Join(dst, "tool.txt")
	info, err := os.Stat(dstFile)
	if err != nil {
		t.Fatal(err)
	}
	if !observedModeMatches(info.Mode(), 0600) {
		t.Fatalf("metadata applied without grant permission: %o", info.Mode().Perm())
	}
	if sameModTime(info.ModTime(), mt) {
		t.Fatal("mtime applied without grant permission")
	}

	// Grant metadata preservation, then update content and metadata.
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst, AllowMetadata: true})
	mustWriteFile(t, srcFile, "v2")
	if err := os.Chmod(srcFile, 0751); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(srcFile, mt, mt); err != nil {
		t.Fatal(err)
	}
	// Dry run must not mutate content or metadata even when requested.
	if code, _, raw := runSyncAPI(a, SyncRequest{Peer: "B", Grant: "docs", Source: src, PreserveTimes: true, PreserveMode: true, DryRun: true}); code != 200 {
		t.Fatalf("dry run: %d %s", code, raw)
	}
	if got, _ := os.ReadFile(dstFile); string(got) != "v1" {
		t.Fatalf("dry run wrote content: %q", got)
	}
	if code, _, raw := runSyncAPI(a, q); code != 200 {
		t.Fatalf("preserve sync: %d %s", code, raw)
	}
	info, err = os.Stat(dstFile)
	if err != nil {
		t.Fatal(err)
	}
	if !observedModeMatches(info.Mode(), 0751) || !sameModTime(info.ModTime(), mt) {
		t.Fatalf("metadata not preserved: mode=%o mtime=%v", info.Mode().Perm(), info.ModTime())
	}
	if got, _ := os.ReadFile(dstFile); string(got) != "v2" {
		t.Fatalf("content %q", got)
	}

	// Metadata applies across a block-delta update.
	big := make([]byte, 3*blockSizeTest)
	rand.New(rand.NewSource(7)).Read(big)
	bigSrc := filepath.Join(src, "big.bin")
	if err := os.WriteFile(bigSrc, big, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bigSrc, 0740); err != nil {
		t.Fatal(err)
	}
	bigMt := time.Unix(1711111111, 500000000)
	if err := os.Chtimes(bigSrc, bigMt, bigMt); err != nil {
		t.Fatal(err)
	}
	if code, _, raw := runSyncAPI(a, q); code != 200 {
		t.Fatalf("big baseline: %d %s", code, raw)
	}
	shifted := append([]byte("new!"), big...)
	if err := os.WriteFile(bigSrc, shifted, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bigSrc, 0740); err != nil {
		t.Fatal(err)
	}
	bigMt = time.Unix(1712222222, 250000000)
	if err := os.Chtimes(bigSrc, bigMt, bigMt); err != nil {
		t.Fatal(err)
	}
	code, res, raw := runSyncAPI(a, q)
	if code != 200 || res.Bytes != 4 {
		t.Fatalf("delta metadata sync: %d %s", code, raw)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "big.bin")); err != nil || !bytes.Equal(got, shifted) {
		t.Fatal("delta output mismatch")
	}
	info, err = os.Stat(filepath.Join(dst, "big.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !observedModeMatches(info.Mode(), 0740) || !sameModTime(info.ModTime(), bigMt) {
		t.Fatalf("delta metadata not preserved: mode=%o mtime=%v", info.Mode().Perm(), info.ModTime())
	}

	// Setuid bits on the source must never reach the receiver.
	if err := os.Chmod(srcFile, os.FileMode(0755)|os.ModeSetuid); err == nil {
		mustWriteFile(t, srcFile, "v3")
		if err := os.Chmod(srcFile, os.FileMode(0755)|os.ModeSetuid); err != nil {
			t.Skip(err)
		}
		info, err = os.Stat(srcFile)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSetuid != 0 {
			if code, _, raw := runSyncAPI(a, q); code != 200 {
				t.Fatalf("setuid source sync: %d %s", code, raw)
			}
			got, err := os.Stat(dstFile)
			if err != nil {
				t.Fatal(err)
			}
			if got.Mode()&os.ModeSetuid != 0 || !observedModeMatches(got.Mode(), 0755) {
				t.Fatalf("unsafe destination mode: %v", got.Mode())
			}
		}
	}
}

const blockSizeTest = 64 * 1024

func sameModTime(a, b time.Time) bool {
	d := a.Sub(b)
	if d < 0 {
		d = -d
	}
	return d <= time.Millisecond
}

func TestNativeSyncGitIgnore(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	mustWriteFile(t, filepath.Join(src, ".gitignore"), "*.tmp\nbuild/\n!important.tmp\n/onlyroot.txt\n")
	mustWriteFile(t, filepath.Join(src, "keep.txt"), "keep")
	mustWriteFile(t, filepath.Join(src, "drop.tmp"), "drop")
	mustWriteFile(t, filepath.Join(src, "important.tmp"), "important")
	mustWriteFile(t, filepath.Join(src, "build/out.txt"), "build")
	mustWriteFile(t, filepath.Join(src, "sub/onlyroot.txt"), "nested")
	mustWriteFile(t, filepath.Join(src, "sub/.gitignore"), "*.md\n!keep.md\n")
	mustWriteFile(t, filepath.Join(src, "sub/doc.md"), "doc")
	mustWriteFile(t, filepath.Join(src, "sub/keep.md"), "keep")
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst})

	// Default remains a plain copy of all non-hidden files.
	if code, _, raw := runSyncAPI(a, SyncRequest{Peer: "B", Grant: "docs", Source: src}); code != 200 {
		t.Fatalf("default sync: %d %s", code, raw)
	}
	for _, name := range []string{"drop.tmp", "build/out.txt", "sub/doc.md"} {
		mustExist(t, filepath.Join(dst, name))
	}
	mustNotExist(t, filepath.Join(dst, ".gitignore"))

	// Opt-in gitignore support filters sender-side and never needs receiver
	// access to ignore files. Dry run also reports only included files.
	dst2 := canonicalTempDir(t)
	addGrant(t, b, SyncGrant{Name: "docs2", Peer: "A", Root: dst2})
	q := SyncRequest{Peer: "B", Grant: "docs2", Source: src, GitIgnore: true}
	code, res, raw := runSyncAPI(a, SyncRequest{Peer: "B", Grant: "docs2", Source: src, GitIgnore: true, DryRun: true})
	if code != 200 {
		t.Fatalf("gitignore dry run: %d %s", code, raw)
	}
	if entries, _ := os.ReadDir(dst2); len(entries) != 0 {
		t.Fatalf("dry run wrote destination: %v", entries)
	}
	gotPlan := map[string]bool{}
	for _, f := range res.Files {
		gotPlan[f.Path] = true
	}
	for _, want := range []string{"keep.txt", "important.tmp", "sub/onlyroot.txt", "sub/keep.md"} {
		if !gotPlan[want] {
			t.Errorf("dry run missing %s: %v", want, gotPlan)
		}
	}
	for _, skip := range []string{"drop.tmp", "build/out.txt", "sub/doc.md", ".gitignore"} {
		if gotPlan[skip] {
			t.Errorf("dry run included excluded %s", skip)
		}
	}
	if code, _, raw := runSyncAPI(a, q); code != 200 {
		t.Fatalf("gitignore sync: %d %s", code, raw)
	}
	for _, name := range []string{"keep.txt", "important.tmp", "sub/onlyroot.txt", "sub/keep.md"} {
		mustExist(t, filepath.Join(dst2, name))
	}
	for _, name := range []string{"drop.tmp", "build/out.txt", "sub/doc.md", ".gitignore"} {
		mustNotExist(t, filepath.Join(dst2, name))
	}

	// Invalid sender-side .gitignore fails closed.
	bad := canonicalTempDir(t)
	mustWriteFile(t, filepath.Join(bad, ".gitignore"), "[unterminated\n")
	mustWriteFile(t, filepath.Join(bad, "x.txt"), "x")
	dst3 := canonicalTempDir(t)
	addGrant(t, b, SyncGrant{Name: "docs3", Peer: "A", Root: dst3})
	if code, _, raw := runSyncAPI(a, SyncRequest{Peer: "B", Grant: "docs3", Source: bad, GitIgnore: true}); code != 409 {
		t.Fatalf("invalid gitignore accepted: %d %s", code, raw)
	}
	if entries, _ := os.ReadDir(dst3); len(entries) != 0 {
		t.Fatal("invalid gitignore still wrote files")
	}
}

func TestNativeSyncWatchOptionsAndDeletion(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	mustWriteFile(t, filepath.Join(src, "watched.txt"), "watched")
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst, AllowDelete: true})
	q := SyncRequest{Peer: "B", Grant: "docs", Source: src, Delete: true}
	if code, _, raw := runSyncAPI(a, q); code != 200 {
		t.Fatalf("baseline: %d %s", code, raw)
	}
	mustExist(t, filepath.Join(dst, "watched.txt"))

	rawWatch := post(t, a, "/v1/sync/watches", map[string]any{
		"action": "add", "peer": "B", "grant": "docs", "source": src, "interval_seconds": 60,
		"delete": true, "gitignore": true, "preserve_times": true, "preserve_mode": true,
	}, 200)
	var watch SyncWatch
	if err := json.Unmarshal(rawWatch, &watch); err != nil {
		t.Fatal(err)
	}
	if !watch.Delete || !watch.GitIgnore || !watch.PreserveTimes || !watch.PreserveMode {
		t.Fatalf("watch options not stored: %+v", watch)
	}
	// Pause so the initial 60-second schedule does not race the fixture, then
	// resume to run once at the next watcher tick.
	post(t, a, "/v1/sync/watches", map[string]any{"action": "pause", "id": watch.ID}, 200)
	if err := os.Remove(filepath.Join(src, "watched.txt")); err != nil {
		t.Fatal(err)
	}
	post(t, a, "/v1/sync/watches", map[string]any{"action": "resume", "id": watch.ID}, 200)
	limit := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Lstat(filepath.Join(dst, "watched.txt")); os.IsNotExist(err) {
			break
		}
		if time.Now().After(limit) {
			t.Fatalf("watch did not delete removed source file")
		}
		time.Sleep(150 * time.Millisecond)
	}
	post(t, a, "/v1/sync/watches", map[string]any{"action": "remove", "id": watch.ID}, 200)
}

func TestNativeSyncHiddenDenied(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	mustWriteFile(t, filepath.Join(src, "visible.txt"), "visible")
	mustWriteFile(t, filepath.Join(src, ".hidden"), "hidden")
	mustWriteFile(t, filepath.Join(src, "dir/.secret"), "secret")
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst})
	if code, _, raw := runSyncAPI(a, SyncRequest{Peer: "B", Grant: "docs", Source: src}); code != 200 {
		t.Fatalf("sync: %d %s", code, raw)
	}
	mustExist(t, filepath.Join(dst, "visible.txt"))
	mustNotExist(t, filepath.Join(dst, ".hidden"))
	mustNotExist(t, filepath.Join(dst, "dir/.secret"))
}

func TestNativeSyncMetadataHeaderValidation(t *testing.T) {
	stateDir, dst := t.TempDir(), canonicalTempDir(t)
	raw := []byte("fixture cert")
	fp := fingerprint(raw)
	d := &daemon{
		dir:     stateDir,
		inbound: make(chan struct{}, 4),
		data: db{
			Peers:  map[string]Peer{"A": {Name: "A", Fingerprint: fp}},
			Grants: map[string]SyncGrant{"docs": {Name: "docs", Peer: "A", Root: dst, Fingerprint: fp, Revision: "rev", AllowMetadata: true}},
		},
	}
	do := func(mode string) int {
		body := "hello"
		r := httptest.NewRequest("PUT", "https://local/peer/v1/sync", strings.NewReader(body))
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: raw}}}
		r.ContentLength = int64(len(body))
		r.Header.Set("X-Sync-Grant", "docs")
		r.Header.Set("X-Sync-Path", fmt.Sprintf("%x", []byte("file.txt")))
		r.Header.Set("X-Sync-Expected", "-")
		r.Header.Set("X-Sync-Revision", "rev")
		r.Header.Set("X-Sync-SHA256", fmt.Sprintf("%x", sha256Sum([]byte(body))))
		if mode != "" {
			r.Header.Set(syncModeHeader, mode)
		}
		w := httptest.NewRecorder()
		d.receiveSync(w, r)
		return w.Code
	}
	if code := do("4755"); code != 400 {
		t.Fatalf("setuid mode header accepted: %d", code)
	}
	if code := do("644"); code != 200 {
		t.Fatalf("valid mode header rejected: %d", code)
	}
}
