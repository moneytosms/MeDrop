package syncplan

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func FuzzManifestReadStaysInRoot(f *testing.F) {
	base := f.TempDir()
	src := filepath.Join(base, "source")
	if err := os.MkdirAll(filepath.Join(src, "child"), 0o700); err != nil {
		f.Fatal(err)
	}
	const fixture = "approved synthetic fixture"
	const nested = "approved nested fixture"
	for path, body := range map[string]string{
		filepath.Join(src, "file"):          fixture,
		filepath.Join(src, "child", "file"): nested,
		filepath.Join(base, "outside"):      "must not read from source root",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			f.Fatal(err)
		}
	}
	// Some platforms don't allow unprivileged symlinks. A failed fixture
	// creation must not make the ordinary path bound checks fail.
	_ = os.Symlink(filepath.Join(base, "outside"), filepath.Join(src, "link"))
	root, err := os.OpenRoot(src)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = root.Close() })
	allowed := make(map[string]os.FileInfo)
	for p, body := range map[string]string{"file": fixture, "child/file": nested} {
		info, err := root.Stat(p)
		if err != nil {
			f.Fatal(err)
		}
		allowed[body] = info
	}

	for _, seed := range []string{"", ".", "file", "child/file", "child", "../outside", "link", "child\\file", strings.Repeat("x", MaxManifestPath+1)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, path string) {
		r, err := OpenManifestFile(root, path)
		if err != nil {
			return
		}
		defer r.Close()
		info, err := r.Stat()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(io.LimitReader(r, 128))
		if err != nil {
			t.Fatal(err)
		}
		if want, ok := allowed[string(body)]; !ok || !os.SameFile(info, want) {
			t.Fatal("opened a file outside the authorized fixture identities")
		}
	})
}
