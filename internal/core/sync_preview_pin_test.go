package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinnedDryRunRejectsDifferentIdentityAndDoesNotWrite(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	mustWriteFile(t, filepath.Join(src, "same.txt"), "same")
	mustWriteFile(t, filepath.Join(src, "update.txt"), "proposed")
	mustWriteFile(t, filepath.Join(src, "new.txt"), "new")
	mustWriteFile(t, filepath.Join(dst, "same.txt"), "same")
	mustWriteFile(t, filepath.Join(dst, "update.txt"), "original")
	addGrant(t, b, SyncGrant{Name: "docs", Peer: "A", Root: dst})
	q := SyncRequest{Peer: "B", Grant: "docs", Source: src, DryRun: true, TargetFingerprint: strings.Repeat("0", 64)}
	if code, _, _ := runSyncAPI(a, q); code != 409 {
		t.Fatal("preview accepted a different pinned identity")
	}
	q.TargetFingerprint = b.status.Fingerprint
	if code, result, raw := runSyncAPI(a, q); code != 200 || len(result.Files) != 3 || len(result.Deleted) != 0 {
		t.Fatalf("preview result: %d %s", code, raw)
	}
	if got, e := os.ReadFile(filepath.Join(dst, "update.txt")); e != nil || string(got) != "original" {
		t.Fatal("dry run changed recipient bytes")
	}
	mustNotExist(t, filepath.Join(dst, "new.txt"))
	q.DryRun = false
	if code, _, _ := runSyncAPI(a, q); code != 409 {
		t.Fatal("pinned preview precondition permitted write mode")
	}
	mustNotExist(t, filepath.Join(dst, "new.txt"))
}
