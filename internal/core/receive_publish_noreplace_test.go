//go:build linux && !android && metadata_android_publish

package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

func TestAndroidPublicationAPIGate(t *testing.T) {
	for _, tc := range []struct {
		api       int
		hasSymbol bool
		want      bool
	}{
		{-1, true, false},
		{26, true, false},
		{29, true, false},
		{30, false, false},
		{30, true, true},
		{35, true, true},
	} {
		if got := androidPublicationAPIAvailable(tc.api, tc.hasSymbol); got != tc.want {
			t.Fatalf("API %d symbol %v available=%v, want %v", tc.api, tc.hasSymbol, got, tc.want)
		}
	}
}

func TestAndroidAtomicPublishNeverOverwritesOrFallsBack(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("destination", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("source", []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join("destination", "file")
	if err := root.WriteFile(target, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := publishReceiveAbsent(root, "source", target); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("collision not rejected atomically: %v", err)
	}
	if got, _ := root.ReadFile(target); string(got) != "old" {
		t.Fatal("existing bytes changed")
	}
	if got, _ := root.ReadFile("source"); string(got) != "new" {
		t.Fatal("failed publish removed the stage")
	}
	for _, errno := range []error{unix.ENOSYS, unix.EINVAL, unix.EXDEV, unix.EPERM} {
		absent := filepath.Join("destination", "absent")
		err := renameReceiveAbsent(root, "source", absent, func(_ *os.File, _ string, _ *os.File, _ string) error { return errno })
		if !errors.Is(err, errno) {
			t.Fatalf("unsupported atomic operation did not propagate: %v", err)
		}
		if _, err := root.Lstat(absent); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("fallback published a destination despite atomic-operation failure")
		}
		if got, _ := root.ReadFile("source"); string(got) != "new" {
			t.Fatal("unsupported atomic operation lost stage")
		}
	}
}

func TestAndroidAtomicPublishRejectsSymlinksAndTraversal(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("real", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("source", []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("real", "alias"); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("source", "source-alias"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{
		{"source", "alias/file"},
		{"source-alias", "real/file"},
		{"source", "../escape"},
		{"real/../source", "real/file"},
	} {
		called := false
		err := renameReceiveAbsent(root, tc[0], tc[1], func(_ *os.File, _ string, _ *os.File, _ string) error {
			called = true
			return nil
		})
		if err == nil || called {
			t.Fatalf("unsafe path reached rename operation: %+v %v", tc, err)
		}
	}
}

func TestAndroidAtomicPublishConcurrentCollision(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"a", "b"} {
		if err := root.WriteFile(name, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan struct {
		name string
		err  error
	}, 2)
	for _, source := range []string{"a", "b"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			<-start
			results <- struct {
				name string
				err  error
			}{name, publishReceiveAbsent(root, name, "final")}
		}(source)
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	for r := range results {
		if r.err == nil {
			successes++
			if got, _ := root.ReadFile("final"); string(got) != r.name {
				t.Fatal("winning atomic publication bytes changed")
			}
			if _, err := root.Lstat(r.name); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("successful rename retained source")
			}
		} else {
			if !errors.Is(r.err, fs.ErrExist) {
				t.Fatalf("unexpected collision error: %v", r.err)
			}
			if got, _ := root.ReadFile(r.name); string(got) != r.name {
				t.Fatal("losing stage was modified")
			}
		}
	}
	if successes != 1 {
		t.Fatalf("atomic no-replace had %d winners", successes)
	}
}
