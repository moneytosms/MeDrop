//go:build darwin && reviewedcreateprototype

package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDarwinReviewedCreatePrototype(t *testing.T) {
	root := canonicalTempDir(t)
	target, stage := filepath.Join(root, "target"), filepath.Join(root, "private")
	for _, dir := range []string{target, stage} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	probe, err := newDarwinReviewedCreate(target, stage)
	if err != nil {
		// Do not skip: this probe's purpose is determining whether the
		// hosted Darwin runtime actually accepts both directory flushes.
		t.Fatalf("host does not provide the required directory behavior: %v", err)
	}
	defer probe.close()
	data := "exact bytes"
	apply := func(name, body string, authorize func() bool) error {
		return probe.publish(t.Context(), name, int64(len(data)), fingerprint([]byte(data)), strings.NewReader(body), authorize)
	}
	yes := func() bool { return true }
	if err := apply("reviewed.txt", data, yes); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "reviewed.txt")); err != nil || string(got) != data {
		t.Fatalf("unexpected output: %q %v", got, err)
	}
	if err := apply("reviewed.txt", data, yes); err == nil {
		t.Fatal("allowed existing file")
	}
	if err := apply("mismatch.txt", "altered", yes); err == nil {
		t.Fatal("allowed different bytes")
	}
	if err := apply("denied.txt", data, func() bool { return false }); err == nil {
		t.Fatal("allowed revoked review")
	}
	if err := os.Symlink("absent", filepath.Join(target, "symlink.txt")); err != nil {
		t.Fatal(err)
	}
	if err := apply("symlink.txt", data, yes); err == nil {
		t.Fatal("allowed symlink destination")
	}
	for _, name := range []string{"mismatch.txt", "denied.txt"} {
		if _, err := os.Lstat(filepath.Join(target, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected output %s: %v", name, err)
		}
	}
	if err := os.Rename(target, target+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := apply("replaced-root.txt", data, yes); err == nil {
		t.Fatal("allowed replaced destination directory")
	}
	for _, dir := range []string{target, stage} {
		if contents, err := os.ReadDir(dir); err != nil || len(contents) != 0 {
			t.Fatalf("unexpected prototype remnants: %v %v", contents, err)
		}
	}
}

func TestDarwinReviewedCreatePrototypeRejectsNonPrivateStaging(t *testing.T) {
	target, stage := canonicalTempDir(t), canonicalTempDir(t)
	if err := os.Chmod(stage, 0755); err != nil {
		t.Fatal(err)
	}
	if got, err := newDarwinReviewedCreate(target, stage); err == nil {
		got.close()
		t.Fatal("accepted staging accessible to other users")
	}
}
