//go:build darwin && !ios

package core

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDarwinGuardedCreateFDCloneNoOverwrite(t *testing.T) {
	base := canonicalTempDir(t)
	state, dst := filepath.Join(base, "State"), filepath.Join(base, "Granted")
	for _, p := range []string{state, dst, filepath.Join(state, ".partial")} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	d := &daemon{dir: state, root: root}
	dir, err := openGuardedCreateDir(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if !isDarwinAPFS(int(dir.Fd())) {
		t.Skip("test fixture filesystem is not APFS; no clone support claimed")
	}
	if err = d.validateGuardedCreateRoot(dir); err != nil {
		t.Fatal(err)
	}
	// An alias/symlinked ancestor must not be accepted by the no-follow walk.
	alias := filepath.Join(base, "alias")
	if err = os.Symlink(dst, alias); err != nil {
		t.Fatal(err)
	}
	if f, err := openGuardedCreateDir(alias); err == nil {
		f.Close()
		t.Fatal("accepted a symlink")
	}
	for _, bad := range []string{base, state, filepath.Join(state, ".partial"), filepath.Join(base, "state")} {
		// The lowercase spelling may not exist on case-sensitive APFS.
		f, err := openGuardedCreateDir(bad)
		if err != nil {
			continue
		}
		err = d.validateGuardedCreateRoot(f)
		f.Close()
		if !errors.Is(err, errGuardedCreateUnsupported) {
			t.Fatalf("accepted overlapping directory %s: %v", bad, err)
		}
	}
	stage, err := d.stageGuardedCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	if _, err = darwinStageMetadata(int(stage.Fd()), 0); err != nil {
		t.Fatal("staged inode is not private/unlinked", err)
	}
	if err = unix.Fsetxattr(int(stage.Fd()), "com.example.unexpected", []byte("x"), 0); err != nil {
		t.Fatal("set unexpected xattr", err)
	}
	if _, err = darwinStageMetadata(int(stage.Fd()), 0); !errors.Is(err, errGuardedCreateUnsupported) {
		t.Fatal("unexpected xattr accepted", err)
	}
	if err = unix.Fremovexattr(int(stage.Fd()), "com.example.unexpected"); err != nil {
		t.Fatal("remove unexpected xattr", err)
	}
	entries, err := os.ReadDir(filepath.Join(state, ".partial"))
	if err != nil || len(entries) != 0 {
		t.Fatal("stage still named", err)
	}
	if _, err = stage.WriteString("reviewed exact bytes"); err != nil || stage.Sync() != nil {
		t.Fatal("write stage", err)
	}
	if !guardedCreateAbsent(dir, "created.txt") {
		t.Fatal("absent filename not recognized")
	}
	if err = linkGuardedCreate(stage, dir, "created.txt"); err != nil {
		t.Fatalf("descriptor clone from unlinked APFS source not supported: %v", err)
	}
	path := filepath.Join(dst, "created.txt")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("unexpected destination mode %v %v", info, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "reviewed exact bytes" {
		t.Fatalf("wrong clone bytes %q %v", got, err)
	}
	if err = linkGuardedCreate(stage, dir, "created.txt"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing name not rejected: %v", err)
	}
	sentinel := filepath.Join(base, "external.txt")
	mustWriteFile(t, sentinel, "unchanged")
	link := filepath.Join(dst, "link.txt")
	if err = os.Symlink(sentinel, link); err != nil {
		t.Fatal(err)
	}
	if guardedCreateAbsent(dir, "link.txt") {
		t.Fatal("symlink treated as absent")
	}
	if err = linkGuardedCreate(stage, dir, "link.txt"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("symlink not rejected: %v", err)
	}
	got, err = os.ReadFile(sentinel)
	if err != nil || string(got) != "unchanged" {
		t.Fatal("external bytes altered")
	}
	if err = unix.Fchmod(int(stage.Fd()), 0644); err != nil {
		t.Fatal(err)
	}
	if err = linkGuardedCreate(stage, dir, "bad-mode.txt"); !errors.Is(err, errGuardedCreateUnsupported) {
		t.Fatal("mode mismatch accepted")
	}
	if !guardedCreateAbsent(dir, "bad-mode.txt") {
		t.Fatal("bad mode file published")
	}
}

func TestDarwinGuardedCreatePairedGrantAndCollision(t *testing.T) {
	a, b := startDaemonPair(t)
	dst := canonicalTempDir(t)
	dir, err := openGuardedCreateDir(dst)
	if err != nil {
		t.Fatal(err)
	}
	supported := isDarwinAPFS(int(dir.Fd()))
	dir.Close()
	if !supported {
		t.Skip("Darwin fixture is not APFS")
	}
	grant := addGrant(t, b, SyncGrant{Name: "reviewed", Peer: "A", Root: dst})
	cert, err := identity(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	client, transport := (&daemon{cert: cert}).clipboardPeerClient(b.status.Fingerprint)
	defer transport.CloseIdleConnections()
	call := func(method, path, data, token string, want int) []byte {
		t.Helper()
		req, err := http.NewRequest(method, peerURL(b.status.Address, path), strings.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set(syncCreateTokenHeader, token)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(res.Body, 4096))
		if err != nil || res.StatusCode != want {
			t.Fatalf("status %d, wanted %d: %s %v", res.StatusCode, want, raw, err)
		}
		return raw
	}
	prepare := func(name, payload string) string {
		t.Helper()
		q := syncCreateSelection{Grant: grant.Name, Revision: grant.Revision, Name: name, Size: int64(len(payload)), SHA256: fingerprint([]byte(payload))}
		raw, _ := json.Marshal(q)
		var receipt syncCreateReceipt
		if json.Unmarshal(call(http.MethodPost, peerSyncPrepareCreatePath, string(raw), "", 200), &receipt) != nil || receipt.syncCreateSelection != q || !validReceivingFingerprint(receipt.Token) {
			t.Fatal("bad reviewed receipt")
		}
		return receipt.Token
	}
	payload := "verified reviewed bytes"
	token := prepare("actual.txt", payload)
	call(http.MethodPut, peerSyncApplyCreatePath, payload, token, 201)
	call(http.MethodPut, peerSyncApplyCreatePath, payload, token, 409)
	got, err := os.ReadFile(filepath.Join(dst, "actual.txt"))
	if err != nil || string(got) != payload {
		t.Fatalf("incorrect bytes %q %v", got, err)
	}
	collision := prepare("collision.txt", "new")
	mustWriteFile(t, filepath.Join(dst, "collision.txt"), "existing")
	call(http.MethodPut, peerSyncApplyCreatePath, "new", collision, 409)
	got, err = os.ReadFile(filepath.Join(dst, "collision.txt"))
	if err != nil || string(got) != "existing" {
		t.Fatal("collision changed")
	}
	wrong := prepare("digest.txt", "yes")
	call(http.MethodPut, peerSyncApplyCreatePath, "not", wrong, 422)
	mustNotExist(t, filepath.Join(dst, "digest.txt"))
	stale := prepare("stale.txt", payload)
	addGrant(t, b, SyncGrant{Name: grant.Name, Peer: grant.Peer, Root: canonicalTempDir(t)})
	call(http.MethodPut, peerSyncApplyCreatePath, payload, stale, 409)
	mustNotExist(t, filepath.Join(dst, "stale.txt"))
}
