// Package syncplan plans and executes safe, explicit one-way directory updates.
package syncplan

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// MaxEntries bounds the plan and directory traversal bookkeeping.
const MaxEntries = 200000

type Options struct {
	Exclude       []string
	IncludeHidden bool
	IgnoreFile    string // optional local file of plain exclude globs (not gitignore syntax)
	GitIgnore     bool   // opt-in: read .gitignore files from the source tree
	PreserveTimes bool   // opt-in: copy source modification times to written files
	PreserveMode  bool   // opt-in: copy safe source permission bits to written files
}
type Entry struct {
	Path          string
	Bytes         int64
	Before, After string
}
type Plan struct {
	Changes       []Entry
	Unchanged     int
	Bytes         int64
	PreserveTimes bool `json:"preserve_times,omitempty"`
	PreserveMode  bool `json:"preserve_mode,omitempty"`
}

func Build(ctx context.Context, src, dst string) (Plan, error) {
	return BuildWithOptions(ctx, src, dst, Options{})
}

func BuildWithOptions(ctx context.Context, src, dst string, opts Options) (Plan, error) {
	p := Plan{Changes: []Entry{}}
	a, b, e := roots(src, dst)
	if e != nil {
		return p, e
	}
	defer a.Close()
	defer b.Close()
	patterns := append([]string(nil), opts.Exclude...)
	if opts.IgnoreFile != "" {
		f, err := os.Open(opts.IgnoreFile)
		if err != nil {
			return p, err
		}
		defer f.Close()
		stat, err := f.Stat()
		if err != nil {
			return p, err
		}
		if !stat.Mode().IsRegular() || stat.Size() > 65536 {
			return p, fmt.Errorf("ignore file must be regular and at most 64 KiB")
		}
		scan := bufio.NewScanner(io.LimitReader(f, 65537))
		for scan.Scan() {
			pattern := strings.TrimSpace(scan.Text())
			if pattern == "" || strings.HasPrefix(pattern, "#") {
				continue
			}
			if strings.HasPrefix(pattern, "!") || strings.Contains(pattern, "**") {
				return p, fmt.Errorf("unsupported ignore glob %q", pattern)
			}
			patterns = append(patterns, pattern)
		}
		if err = scan.Err(); err != nil {
			return p, err
		}
	}
	if len(patterns) > 256 {
		return p, fmt.Errorf("too many exclusions")
	}
	for _, pattern := range patterns {
		if _, e = filepath.Match(pattern, ""); e != nil {
			return p, e
		}
	}
	visited := 0
	var ignore GitIgnore
	e = fs.WalkDir(a.FS(), ".", func(name string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if name == "." {
			if opts.GitIgnore {
				return ignore.Load(a, "")
			}
			return nil
		}
		visited++
		if visited > MaxEntries {
			return fmt.Errorf("sync exceeds %d entries", MaxEntries)
		}
		if !opts.IncludeHidden && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		for _, pattern := range patterns {
			matched, _ := filepath.Match(pattern, filepath.FromSlash(name))
			base, _ := filepath.Match(pattern, d.Name())
			if matched || base {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
		}
		if opts.GitIgnore && ignore.Ignore(name, d.IsDir()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if opts.GitIgnore {
				if e = ignore.Load(a, name); e != nil {
					return e
				}
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", name)
		}
		path := filepath.FromSlash(name)
		after, n, e := digest(ctx, a, path)
		if e != nil {
			return e
		}
		if e = checkParents(b, path, false); e != nil && !os.IsNotExist(e) {
			return e
		}
		before, _, e := digest(ctx, b, path)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if before == after {
			p.Unchanged++
			return nil
		}
		if n > 0 && p.Bytes > int64(^uint64(0)>>1)-n {
			return fmt.Errorf("planned byte count overflow")
		}
		p.Changes = append(p.Changes, Entry{path, n, before, after})
		p.Bytes += n
		return nil
	})
	p.PreserveTimes = opts.PreserveTimes
	p.PreserveMode = opts.PreserveMode
	return p, e
}

func roots(src, dst string) (*os.Root, *os.Root, error) {
	a, e := os.OpenRoot(src)
	if e != nil {
		return nil, nil, e
	}
	b, e := os.OpenRoot(dst)
	if e != nil {
		a.Close()
		return nil, nil, e
	}
	ai, e1 := a.Stat(".")
	bi, e2 := b.Stat(".")
	if e1 != nil || e2 != nil || os.SameFile(ai, bi) {
		a.Close()
		b.Close()
		return nil, nil, fmt.Errorf("source and destination must be distinct accessible directories")
	}
	// Avoid copying a destination back into one of its ancestors (or vice versa).
	x, e1 := filepath.EvalSymlinks(src)
	y, e2 := filepath.EvalSymlinks(dst)
	if e1 != nil || e2 != nil {
		a.Close()
		b.Close()
		return nil, nil, fmt.Errorf("cannot resolve sync roots")
	}
	x, _ = filepath.Abs(x)
	y, _ = filepath.Abs(y)
	for _, pair := range [][2]string{{x, y}, {y, x}} {
		if rel, e := filepath.Rel(pair[0], pair[1]); e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			a.Close()
			b.Close()
			return nil, nil, fmt.Errorf("sync roots may not overlap")
		}
	}
	return a, b, nil
}

type reader struct {
	ctx context.Context
	r   io.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}

func regular(root *os.Root, path string) (*os.File, error) {
	if !filepath.IsLocal(path) || path == "." || filepath.Clean(path) != path {
		return nil, fmt.Errorf("invalid sync path %q", path)
	}
	s, e := root.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !s.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	f, e := root.Open(path)
	if e != nil {
		return nil, e
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || !os.SameFile(s, st) {
		f.Close()
		return nil, fmt.Errorf("file changed during open: %s", path)
	}
	return f, nil
}

func digest(ctx context.Context, root *os.Root, path string) (string, int64, error) {
	f, e := regular(root, path)
	if e != nil {
		return "", 0, e
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, reader{ctx, f})
	if e != nil {
		return "", n, e
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// Apply copies only changed files, never removes unrelated files, and stages each
// file before atomic commit. The operation is not a whole-directory transaction.
func Apply(ctx context.Context, src, dst string, p Plan) error {
	_, err := ApplyWithStats(ctx, src, dst, p)
	return err
}

// ApplyStats counts committed bytes sourced from the old destination versus the new source.
// Both files still have to be read locally for matching and verification.
type ApplyStats struct {
	ReusedBytes  int64
	ChangedBytes int64
}

func ApplyWithStats(ctx context.Context, src, dst string, p Plan) (ApplyStats, error) {
	var total ApplyStats
	a, b, e := roots(src, dst)
	if e != nil {
		return total, e
	}
	defer a.Close()
	defer b.Close()
	for _, v := range p.Changes {
		var done ApplyStats
		if e = applyOne(ctx, a, b, v, &done, p.PreserveTimes, p.PreserveMode); e != nil {
			return total, fmt.Errorf("%s: %w", v.Path, e)
		}
		total.ReusedBytes += done.ReusedBytes
		total.ChangedBytes += done.ChangedBytes
	}
	return total, nil
}

func applyOne(ctx context.Context, a, b *os.Root, v Entry, stats *ApplyStats, preserveTimes, preserveMode bool) error {
	f, e := regular(a, v.Path)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = ctx.Err(); e != nil {
		return e
	}
	info, e := f.Stat()
	if e != nil {
		return e
	}
	if e = checkParents(b, v.Path, true); e != nil {
		return e
	}
	var random [16]byte
	if _, e = rand.Read(random[:]); e != nil {
		return e
	}
	tmp := filepath.Join(filepath.Dir(v.Path), ".receive-"+hex.EncodeToString(random[:]))
	out, e := b.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer b.Remove(tmp)
	hash := sha256.New()
	sink := io.MultiWriter(out, hash)
	var n int64
	var copyErr error
	if v.Before != "" && v.Bytes >= 2*blockSize {
		var before *os.File
		before, copyErr = regular(b, v.Path)
		if copyErr == nil {
			defer before.Close()
			n, copyErr = writeShiftedDelta(ctx, sink, f, before, stats)
		}
	} else {
		n, copyErr = io.Copy(sink, reader{ctx, f})
		stats.ChangedBytes = n
	}
	var chmodErr error
	if preserveMode {
		// Keep only portable permission bits; never setuid/setgid/sticky.
		chmodErr = out.Chmod(info.Mode().Perm() & 0777)
	}
	syncErr := out.Sync()
	closeErr := out.Close()
	for _, err := range []error{copyErr, chmodErr, syncErr, closeErr} {
		if err != nil {
			return err
		}
	}
	if preserveTimes {
		mt := info.ModTime()
		if e = b.Chtimes(tmp, mt, mt); e != nil {
			return e
		}
	}
	if n != v.Bytes || hex.EncodeToString(hash.Sum(nil)) != v.After {
		return fmt.Errorf("source changed since planning")
	}
	current, _, e := digest(ctx, b, v.Path)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if current != v.Before {
		return fmt.Errorf("destination changed since planning")
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if current == "" {
		return b.Link(tmp, v.Path)
	} // Atomic, never overwrites a newly-created destination.
	return b.Rename(tmp, v.Path)
}

const blockSize = 64 * 1024

// writeDelta selects old destination blocks only when their bytes match the
// source at the same offset. It uses constant memory. The caller verifies the
// digest of the staged output and both sides' plan preconditions before commit.
func writeDelta(ctx context.Context, dst io.Writer, source io.Reader, old io.ReaderAt, stats *ApplyStats) (int64, error) {
	input, reusable := make([]byte, blockSize), make([]byte, blockSize)
	var offset int64
	for {
		n, err := io.ReadFull(reader{ctx, source}, input)
		if err == io.EOF {
			return offset, nil
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			return offset, err
		}
		data := input[:n]
		oldN, oldErr := old.ReadAt(reusable[:n], offset)
		reused := oldN == n && oldErr == nil && bytes.Equal(reusable[:n], data)
		if reused {
			data = reusable[:n]
		}
		if err := ctx.Err(); err != nil {
			return offset, err
		}
		written, writeErr := dst.Write(data)
		if writeErr != nil {
			return offset + int64(written), writeErr
		}
		if written != n {
			return offset + int64(written), io.ErrShortWrite
		}
		if reused {
			stats.ReusedBytes += int64(n)
		} else {
			stats.ChangedBytes += int64(n)
		}
		offset += int64(n)
		if err == io.ErrUnexpectedEOF {
			return offset, nil
		}
	}
}

// checkParents rejects symbolic directories even if they currently stay inside
// the root. Root still provides confinement if names change between checks.
func checkParents(root *os.Root, path string, create bool) error {
	parent := filepath.Dir(path)
	if parent == "." {
		return nil
	}
	current := ""
	for _, part := range strings.Split(parent, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := root.Lstat(current)
		if os.IsNotExist(err) && create {
			if err = root.Mkdir(current, 0700); err != nil && !os.IsExist(err) {
				return err
			}
			info, err = root.Lstat(current)
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("non-directory or symbolic parent: %s", current)
		}
	}
	return nil
}
