package syncplan

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func requireUnixMetadata(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode and timestamp preservation semantics")
	}
}

func sameMtime(a, b time.Time) bool {
	d := a.Sub(b)
	if d < 0 {
		d = -d
	}
	return d <= time.Millisecond
}

func TestPreserveTimesAndMode(t *testing.T) {
	requireUnixMetadata(t)
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	mt := time.Unix(1700000000, 123456789)
	srcNew := filepath.Join(src, "new.txt")
	srcChanged := filepath.Join(src, "changed.txt")
	if err := os.WriteFile(srcNew, []byte("new content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcChanged, []byte("after"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{srcNew, srcChanged} {
		if err := os.Chmod(p, 0751); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	dstChanged := filepath.Join(dst, "changed.txt")
	if err := os.WriteFile(dstChanged, []byte("before"), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1600000000, 0)
	if err := os.Chtimes(dstChanged, old, old); err != nil {
		t.Fatal(err)
	}
	p, err := BuildWithOptions(ctx, src, dst, Options{PreserveTimes: true, PreserveMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if !p.PreserveTimes || !p.PreserveMode {
		t.Fatalf("plan lost preservation flags: %+v", p)
	}
	if _, err := ApplyWithStats(ctx, src, dst, p); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"new.txt": "new content", "changed.txt": "after"} {
		full := filepath.Join(dst, name)
		content, err := os.ReadFile(full)
		if err != nil || string(content) != want {
			t.Fatalf("%s content %q: %v", name, content, err)
		}
		info, err := os.Stat(full)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0751 {
			t.Errorf("%s mode %o, want 751", name, info.Mode().Perm())
		}
		if !sameMtime(info.ModTime(), mt) {
			t.Errorf("%s mtime %v, want %v", name, info.ModTime(), mt)
		}
	}
}

func TestPreserveModeStripsSetuidAndSticky(t *testing.T) {
	requireUnixMetadata(t)
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	path := filepath.Join(src, "tool")
	if err := os.WriteFile(path, []byte("binary-ish"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, os.FileMode(0755)|os.ModeSetuid|os.ModeSetgid|os.ModeSticky); err != nil {
		t.Skip(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSetuid == 0 {
		t.Skip("filesystem did not retain setuid bit for test fixture")
	}
	p, err := BuildWithOptions(ctx, src, dst, Options{PreserveMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyWithStats(ctx, src, dst, p); err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(filepath.Join(dst, "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode().Perm() != 0755 || got.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		t.Fatalf("unsafe mode preserved: %v", got.Mode())
	}
}

func TestMetadataNotPreservedByDefault(t *testing.T) {
	requireUnixMetadata(t)
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	path := filepath.Join(src, "tool")
	mt := time.Unix(1500000000, 0)
	if err := os.WriteFile(path, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0751); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
	p, err := Build(ctx, src, dst)
	if err != nil {
		t.Fatal(err)
	}
	if p.PreserveMode || p.PreserveTimes {
		t.Fatal("default plan enabled metadata preservation")
	}
	if _, err := ApplyWithStats(ctx, src, dst, p); err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(filepath.Join(dst, "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode().Perm() != 0600 {
		t.Fatalf("default mode changed: %o", got.Mode().Perm())
	}
	if sameMtime(got.ModTime(), mt) {
		t.Fatalf("default unexpectedly preserved mtime")
	}
}

func TestPreserveMetadataWithDeltaAndConflict(t *testing.T) {
	requireUnixMetadata(t)
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	old := make([]byte, 3*blockSize)
	rand.New(rand.NewSource(41)).Read(old)
	want := append([]byte("shift"), old...)
	mt := time.Unix(1712345678, 987654321)
	if err := os.WriteFile(filepath.Join(dst, "payload"), old, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "payload"), want, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(src, "payload"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(src, "payload"), mt, mt); err != nil {
		t.Fatal(err)
	}
	p, err := BuildWithOptions(ctx, src, dst, Options{PreserveTimes: true, PreserveMode: true})
	if err != nil {
		t.Fatal(err)
	}
	// A stale destination must still fail with metadata preservation enabled.
	concurrent := []byte("concurrent writer")
	if err := os.WriteFile(filepath.Join(dst, "payload"), concurrent, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyWithStats(ctx, src, dst, p); err == nil {
		t.Fatal("accepted stale destination with metadata preservation")
	}
	if got, err := os.ReadFile(filepath.Join(dst, "payload")); err != nil || !bytes.Equal(got, concurrent) {
		t.Fatal("conflicting apply mutated destination")
	}

	// Rebuild and apply the delta with metadata enabled.
	old = make([]byte, 3*blockSize)
	rand.New(rand.NewSource(41)).Read(old)
	if err := os.WriteFile(filepath.Join(dst, "payload"), old, 0600); err != nil {
		t.Fatal(err)
	}
	p, err = BuildWithOptions(ctx, src, dst, Options{PreserveTimes: true, PreserveMode: true})
	if err != nil {
		t.Fatal(err)
	}
	stats, err := ApplyWithStats(ctx, src, dst, p)
	if err != nil {
		t.Fatal(err)
	}
	if stats.ReusedBytes == 0 {
		t.Fatalf("expected block reuse, got %+v", stats)
	}
	got, err := os.ReadFile(filepath.Join(dst, "payload"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("delta output or metadata apply failed")
	}
	info, err := os.Stat(filepath.Join(dst, "payload"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0750 {
		t.Errorf("mode %o, want 750", info.Mode().Perm())
	}
	if !sameMtime(info.ModTime(), mt) {
		t.Errorf("mtime %v, want %v", info.ModTime(), mt)
	}
}

func TestPreserveMetadataDryRunNonMutating(t *testing.T) {
	requireUnixMetadata(t)
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	mt := time.Unix(1720000000, 0)
	old := time.Unix(1500000000, 0)
	if err := os.WriteFile(filepath.Join(src, "file.txt"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(src, "file.txt"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(src, "file.txt"), mt, mt); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dst, "file.txt")
	if err := os.WriteFile(target, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(target, old, old); err != nil {
		t.Fatal(err)
	}
	p, err := BuildWithOptions(ctx, src, dst, Options{PreserveTimes: true, PreserveMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Changes) != 1 {
		t.Fatalf("unexpected plan: %+v", p)
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != "old" {
		t.Fatal("dry run changed destination content")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0644 || !sameMtime(info.ModTime(), old) {
		t.Fatalf("dry run changed destination metadata: %v %v", info.Mode(), info.ModTime())
	}
}
