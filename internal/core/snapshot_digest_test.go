package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestSnapshotCommitmentRejectsTamperedSpoolBeforeNetwork(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snap")
	original := []byte("saved bytes")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(original)
	file := File{Path: path, Name: "sample.txt", Size: int64(len(original)), Digest: strconv.FormatInt(info.ModTime().UnixNano(), 10), ExpectedSHA256: hex.EncodeToString(sum[:])}
	store, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	data := db{Queue: []Job{{ID: random(), Spooled: true, Files: []File{file}, Kind: "file", Status: "queued"}}}
	if _, err = store.load(); err != nil {
		t.Fatal(err)
	}
	if err = store.save(data); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.load()
	if err != nil || len(loaded.Queue) != 1 || len(loaded.Queue[0].Files) != 1 || loaded.Queue[0].Files[0].ExpectedSHA256 != file.ExpectedSHA256 {
		t.Fatal("snapshot digest not durable")
	}
	// Same length and original mtime defeat ordinary source metadata checks.
	if err = os.WriteFile(path, []byte("other bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	_, err = sendFile(context.Background(), &http.Client{Transport: rejectSnapshotNetwork{t}}, Peer{}, loaded.Queue[0], 0, loaded.Queue[0].Files[0], nil)
	if err == nil || !strings.Contains(err.Error(), "snapshotted bytes changed") {
		t.Fatalf("did not reject tampered spool digest: %v", err)
	}
}

type rejectSnapshotNetwork struct{ t *testing.T }

func (r rejectSnapshotNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	r.t.Fatal("tampered snapshot reached network")
	return nil, nil
}
