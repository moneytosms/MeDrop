package tui

import (
	"context"
	"crypto/sha256"
	"deviceshare/internal/client"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

const browserFileMax = 16 << 20

type browserFileSnapshot struct {
	path, name, digest string
	data               []byte
}

func freezeBrowserFile(ctx context.Context, path string) (*browserFileSnapshot, error) {
	fail := errors.New("choose a regular local file up to 16 MiB")
	if ctx.Err() != nil || path == "" || len(path) > 4096 || !utf8.ValidString(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\x00\r\n") || runtime.GOOS == "windows" && strings.HasPrefix(path, `\\`) {
		return nil, fail
	}
	before, e := os.Lstat(path)
	if e != nil || !before.Mode().IsRegular() || before.Size() < 0 || before.Size() > browserFileMax {
		return nil, fail
	}
	name := filepath.Base(path)
	if _, e = client.DescribeClipboardFileRef(client.ClipboardFileRef{Name: name, SizeBytes: before.Size()}); e != nil {
		return nil, fail
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, fail
	}
	defer f.Close()
	actual, e := f.Stat()
	current, ce := os.Lstat(path)
	same := func(a, b os.FileInfo) bool {
		return a != nil && b != nil && a.Mode().IsRegular() && b.Mode().IsRegular() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
	}
	if e != nil || ce != nil || !same(before, actual) || !same(actual, current) {
		return nil, fail
	}
	data := make([]byte, int(actual.Size()))
	for n := 0; n < len(data); {
		if ctx.Err() != nil {
			return nil, fail
		}
		read, e := io.ReadFull(f, data[n:min(n+64<<10, len(data))])
		if e != nil {
			return nil, fail
		}
		n += read
	}
	after, e := f.Stat()
	if e != nil || !same(actual, after) || ctx.Err() != nil {
		return nil, fail
	}
	digest := sha256.Sum256(data)
	return &browserFileSnapshot{path: path, name: name, digest: hex.EncodeToString(digest[:]), data: data}, nil
}

// stageBrowserFile creates only a private disposable file after the review
// is confirmed. The source is never reopened: the previously frozen bytes
// are the only content served. Caller must invoke cleanup after serving.
func stageBrowserFile(ctx context.Context, s *browserFileSnapshot) (path string, cleanup func(), err error) {
	noop := func() {}
	fail := errors.New("reviewed snapshot unavailable")
	if s == nil || ctx.Err() != nil || len(s.data) > browserFileMax {
		return "", noop, fail
	}
	digest := sha256.Sum256(s.data)
	if hex.EncodeToString(digest[:]) != s.digest {
		return "", noop, fail
	}
	if _, e := client.DescribeClipboardFileRef(client.ClipboardFileRef{Name: s.name, SizeBytes: int64(len(s.data))}); e != nil {
		return "", noop, fail
	}
	dir, e := os.MkdirTemp("", "device-share-browser-")
	if e != nil {
		return "", noop, fail
	}
	path = filepath.Join(dir, s.name)
	cleanup = func() { _ = os.Remove(path); _ = os.Remove(dir) }
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		cleanup()
		return "", noop, fail
	}
	n, e := f.Write(s.data)
	closeErr := f.Close()
	if e != nil || n != len(s.data) || closeErr != nil || ctx.Err() != nil {
		cleanup()
		return "", noop, fail
	}
	return path, cleanup, nil
}
