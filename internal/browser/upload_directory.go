package browser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode/utf8"
)

// UploadDirectory owns a held filesystem root for a reviewed, existing
// directory. A one-use serving attempt takes ownership of the root. The
// original path is never reopened for writing.
type UploadDirectory struct {
	mu   sync.Mutex
	root *os.Root
	path string
	info os.FileInfo
}

func (*UploadDirectory) Format(w fmt.State, _ rune) {
	_, _ = io.WriteString(w, "[reviewed upload directory]")
}
func (*UploadDirectory) MarshalJSON() ([]byte, error) { return []byte("null"), nil }
func (d *UploadDirectory) Path() string {
	if d == nil {
		return ""
	}
	return d.path
}

// Close releases an unused selection. If serving already took ownership,
// its lifecycle is responsible for closing the root after handlers exit.
func (d *UploadDirectory) Close() error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	root := d.root
	d.root = nil
	d.mu.Unlock()
	if root != nil {
		return root.Close()
	}
	return nil
}
func canonicalUploadDirectory(path string) bool {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return false
	}
	if path == "" || len(path) > 4096 || !utf8.ValidString(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path || strings.ContainsAny(path, "\x00\r\n") || runtime.GOOS == "windows" && strings.HasPrefix(path, `\\`) {
		return false
	}
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || filepath.Clean(resolved) != path {
		return false
	}
	info, e := os.Lstat(path)
	return e == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}
func PrepareUploadDirectory(ctx context.Context, path string) (*UploadDirectory, error) {
	fail := errors.New("choose a canonical existing local directory (no filesystem root or symlink components)")
	if ctx.Err() != nil || !canonicalUploadDirectory(path) {
		return nil, fail
	}
	root, e := os.OpenRoot(path)
	if e != nil {
		return nil, fail
	}
	stable, e := root.Stat(".")
	if e != nil || !stable.IsDir() || ctx.Err() != nil || !canonicalUploadDirectory(path) {
		root.Close()
		return nil, fail
	}
	// Compare a separately opened path with the held directory root, not a
	// lazily resolved path-only FileInfo (notably on Windows).
	current, e := os.OpenRoot(path)
	if e != nil {
		root.Close()
		return nil, fail
	}
	currentInfo, statErr := current.Stat(".")
	current.Close()
	if statErr != nil || !os.SameFile(stable, currentInfo) {
		root.Close()
		return nil, fail
	}
	return &UploadDirectory{root: root, path: path, info: stable}, nil
}
func (d *UploadDirectory) take(ctx context.Context) (*os.Root, error) {
	fail := errors.New("reviewed upload directory changed or unavailable")
	if d == nil {
		return nil, fail
	}
	d.mu.Lock()
	held := d.root
	d.root = nil
	d.mu.Unlock()
	if held == nil {
		return nil, fail
	}
	ok := false
	defer func() {
		if !ok {
			held.Close()
		}
	}()
	if ctx.Err() != nil || !canonicalUploadDirectory(d.path) {
		return nil, fail
	}
	still, e := held.Stat(".")
	if e != nil || !os.SameFile(d.info, still) {
		return nil, fail
	}
	current, e := os.OpenRoot(d.path)
	if e != nil {
		return nil, fail
	}
	currentInfo, statErr := current.Stat(".")
	current.Close()
	if statErr != nil || !os.SameFile(d.info, currentInfo) || ctx.Err() != nil {
		return nil, fail
	}
	ok = true
	return held, nil
}
