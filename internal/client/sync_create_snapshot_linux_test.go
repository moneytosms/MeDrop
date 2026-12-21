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

func TestReviewedBatchSourceDirectoryStaysAnchored(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "selected")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one.txt", "two.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	names := []string{"one.txt", "two.txt"}
	sizes := []int64{7, 7}
	files, err := FreezeReviewedCreateBatch(dir, names, sizes)
	if err != nil || len(files) != 2 || string(files[0]) != names[0] || string(files[1]) != names[1] {
		t.Fatalf("batch freeze: %q %v", files, err)
	}
	if _, err := FreezeReviewedCreateBatch(dir, names, []int64{MaxReviewedCreateBytes, 1}); err == nil {
		t.Fatal("accepted aggregate above the cap")
	}
	parent, err := openReviewedCreateSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(parent)
	if err := os.Rename(dir, filepath.Join(base, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, names[1]), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := freezeReviewedCreateAt(parent, names[1], sizes[1])
	if err != nil || string(got) != names[1] {
		t.Fatalf("held directory not used: %q %v", got, err)
	}
}
