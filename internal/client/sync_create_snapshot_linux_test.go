//go:build linux && !android

package client

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestFreezeReviewedCreateFile(t *testing.T) {
	dir := t.TempDir()
	name := "selected.txt"
	original := filepath.Join(dir, name)
	if err := os.WriteFile(original, []byte("expected"), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := FreezeReviewedCreateFile(dir, name, 8)
	if err != nil || string(data) != "expected" {
		t.Fatalf("freeze: %q %v", data, err)
	}
	if err := os.WriteFile(original, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if string(data) != "expected" {
		t.Fatal("snapshot changed with source")
	}
	if err := os.Symlink(original, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"link", "fifo", "missing", ".", "../escape"} {
		if _, err := FreezeReviewedCreateFile(dir, name, 3); err == nil {
			t.Errorf("accepted non-regular or unselected source %q", name)
		}
	}
	if _, err := FreezeReviewedCreateFile(dir, "selected.txt", 8); err == nil {
		t.Fatal("accepted changed size")
	}
}
