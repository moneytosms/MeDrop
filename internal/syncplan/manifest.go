package syncplan

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const MaxManifestFiles = 4096
const MaxManifestPath = 1024

type ManifestEntry struct {
	Path   string   `json:"path"`
	Size   int64    `json:"size"`
	SHA256 [32]byte `json:"sha256"`
}

func OpenManifestFile(root *os.Root, path string) (*os.File, error) {
	if root == nil || path == "." || len(path) > MaxManifestPath || !fs.ValidPath(path) || strings.ContainsAny(path, "\\:\x00\r\n") {
		return nil, fmt.Errorf("invalid manifest path")
	}
	local := filepath.FromSlash(path)
	if e := checkParents(root, local, false); e != nil {
		return nil, e
	}
	return regular(root, local)
}

// BuildManifest returns lexical-order, source-root confined file identities.
// Receiver authorization must be independent from this untrusted manifest.
func BuildManifest(ctx context.Context, root *os.Root, opts Options) ([]ManifestEntry, error) {
	if root == nil || opts.IgnoreFile != "" || opts.GitIgnore || len(opts.Exclude) > 256 {
		return nil, fmt.Errorf("invalid manifest options")
	}
	for _, p := range opts.Exclude {
		if _, e := filepath.Match(p, "x"); e != nil {
			return nil, e
		}
	}
	entries := make([]ManifestEntry, 0)
	visited := 0
	e := fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if path == "." {
			return nil
		}
		visited++
		if visited > MaxEntries {
			return fmt.Errorf("manifest traversal exceeds %d entries", MaxEntries)
		}
		skip := !opts.IncludeHidden && strings.HasPrefix(d.Name(), ".")
		for _, p := range opts.Exclude {
			a, _ := filepath.Match(p, filepath.FromSlash(path))
			b, _ := filepath.Match(p, d.Name())
			if a || b {
				skip = true
				break
			}
		}
		if skip {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unsupported manifest entry %q", path)
		}
		if len(entries) >= MaxManifestFiles {
			return fmt.Errorf("manifest exceeds %d files", MaxManifestFiles)
		}
		f, e := OpenManifestFile(root, path)
		if e != nil {
			return e
		}
		h := sha256.New()
		n, e := io.Copy(h, reader{ctx, f})
		closeErr := f.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
		var digest [32]byte
		copy(digest[:], h.Sum(nil))
		entries = append(entries, ManifestEntry{Path: path, Size: n, SHA256: digest})
		return nil
	})
	if e != nil {
		return nil, e
	}
	return entries, nil
}
