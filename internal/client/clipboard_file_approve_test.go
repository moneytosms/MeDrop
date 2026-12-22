package client

import (
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestReviewedNoticeStreamWithholdsLastChunkOnDigestMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture")
	if e := os.WriteFile(path, []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	f, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		t.Fatal(e)
	}
	expected := sha256.Sum256([]byte("original"))
	if e = os.WriteFile(path, []byte("replaced"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(path, before.ModTime(), before.ModTime()); e != nil {
		t.Fatal(e)
	}
	r := &noticeFileReader{f: f, state: before, left: before.Size(), digest: sha256.New(), expected: expected}
	got, e := io.ReadAll(r)
	if e == nil || len(got) >= len("original") {
		t.Fatal("changed bytes can complete the declared upload")
	}
}
