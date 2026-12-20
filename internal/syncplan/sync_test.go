package syncplan

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestIncremental(t *testing.T) {
	ctx := context.Background()
	a, b := t.TempDir(), t.TempDir()
	write := func(dir, name, value string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(a, "new", "first")
	write(a, "changed", "second")
	write(b, "changed", "old")
	write(b, "keep", "unrelated")
	write(a, "skip", "excluded")
	p, e := BuildWithOptions(ctx, a, b, Options{Exclude: []string{"skip"}})
	if e != nil || len(p.Changes) != 2 || p.Bytes != 11 {
		t.Fatalf("%+v, %v", p, e)
	}
	if _, e = os.Stat(filepath.Join(b, "new")); !os.IsNotExist(e) {
		t.Fatal("planning wrote to destination")
	}
	if e = Apply(ctx, a, b, p); e != nil {
		t.Fatal(e)
	}
	changed, _ := os.ReadFile(filepath.Join(b, "changed"))
	if string(changed) != "second" {
		t.Fatal(string(changed))
	}
	if _, e = os.Stat(filepath.Join(b, "keep")); e != nil {
		t.Fatal(e)
	}
	p, e = BuildWithOptions(ctx, a, b, Options{Exclude: []string{"skip"}})
	if e != nil || len(p.Changes) != 0 || p.Unchanged != 2 {
		t.Fatalf("%+v, %v", p, e)
	}
	write(a, "new", "future")
	p, e = BuildWithOptions(ctx, a, b, Options{Exclude: []string{"skip"}})
	if e != nil {
		t.Fatal(e)
	}
	write(b, "new", "concurrent")
	if Apply(ctx, a, b, p) == nil {
		t.Fatal("accepted stale destination")
	}
}

func TestConfinement(t *testing.T) {
	a, b, outside := t.TempDir(), t.TempDir(), t.TempDir()
	if e := os.WriteFile(filepath.Join(outside, "private"), []byte("private"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, filepath.Join(b, "escape")); e != nil {
		t.Skip(e)
	}
	if e := os.Mkdir(filepath.Join(a, "escape"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(a, "escape", "private"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := Build(context.Background(), a, b); e == nil {
		t.Fatal("followed escaping symlink")
	}
	bytes, e := os.ReadFile(filepath.Join(outside, "private"))
	if e != nil || string(bytes) != "private" {
		t.Fatal("outside content affected")
	}
}

func TestBlockReuse(t *testing.T) {
	ctx := context.Background()
	a, b := t.TempDir(), t.TempDir()
	before := make([]byte, 4*blockSize)
	after := append([]byte(nil), before...)
	after[blockSize+27] = 19
	if e := os.WriteFile(filepath.Join(b, "sample"), before, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(a, "sample"), after, 0600); e != nil {
		t.Fatal(e)
	}
	p, e := Build(ctx, a, b)
	if e != nil {
		t.Fatal(e)
	}
	stats, e := ApplyWithStats(ctx, a, b, p)
	if e != nil || stats.ReusedBytes != 3*blockSize || stats.ChangedBytes != blockSize {
		t.Fatalf("%+v %v", stats, e)
	}
	content, e := os.ReadFile(filepath.Join(b, "sample"))
	if e != nil || !bytes.Equal(content, after) {
		t.Fatal("incorrect result")
	}
	t.Logf("reused=%d changed=%d", stats.ReusedBytes, stats.ChangedBytes)
}

func TestIgnoreFileDryRun(t *testing.T) {
	ctx := context.Background()
	a, b := t.TempDir(), t.TempDir()
	patterns := filepath.Join(t.TempDir(), "ignore")
	for path, value := range map[string]string{patterns: "# comment\n*.tmp\n", filepath.Join(a, "scratch.tmp"): "ignored", filepath.Join(a, "keep.md"): "kept"} {
		if e := os.WriteFile(path, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	p, e := BuildWithOptions(ctx, a, b, Options{IgnoreFile: patterns})
	if e != nil || len(p.Changes) != 1 || p.Changes[0].Path != "keep.md" {
		t.Fatalf("%+v %v", p, e)
	}
	if entries, e := os.ReadDir(b); e != nil || len(entries) != 0 {
		t.Fatal("dry run changed destination")
	}
}

func TestShiftedBlockReuse(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	old := make([]byte, 3*blockSize)
	rand.New(rand.NewSource(23)).Read(old)
	want := append([]byte{42}, old...)
	if err := os.WriteFile(filepath.Join(a, "payload"), want, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b, "payload"), old, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := Build(context.Background(), a, b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ApplyWithStats(context.Background(), a, b, p)
	if err != nil || got.ChangedBytes != 1 || got.ReusedBytes != int64(len(old)) {
		t.Fatalf("%+v %v", got, err)
	}
	observed, err := os.ReadFile(filepath.Join(b, "payload"))
	if err != nil || !bytes.Equal(observed, want) {
		t.Fatal("incorrect reconstructed output")
	}
	t.Logf("reused=%d changed=%d", got.ReusedBytes, got.ChangedBytes)
}
