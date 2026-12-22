package client

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPreparedClipboardPNGRejectsNonPNGAndSymlink(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not.png")
	if err := os.WriteFile(path, []byte("not PNG"), 0600); err != nil {
		t.Fatal(err)
	}
	if p, err := PrepareClipboardPNG(path); err == nil || p != nil {
		t.Fatal("invalid PNG accepted")
	}
	link := path + ".link"
	if err := os.Symlink(path, link); err != nil {
		t.Skip("symlink unavailable")
	}
	if p, err := PrepareClipboardPNG(link); err == nil || p != nil {
		t.Fatal("symlink accepted")
	}
}
