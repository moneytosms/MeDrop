//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestLookaheadOpenRejectsSubstitutedFIFOWithoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo")
	if err := unix.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		f, err := openLookaheadSource(path)
		if err == nil {
			_, err = f.Stat()
			f.Close()
		}
		done <- err
	}()
	select {
	case <-done:
		// The open may succeed but the descriptor must be checked before
		// reading. Verify queuing a special file is rejected.
		if f, err := prepareSendSourceWith(t.Context(), File{Path: path}, openLookaheadSource, true); err == nil {
			f.file.Close()
			t.Fatal("FIFO was accepted")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lookahead blocked on a changed source")
	}
	// Exercise replacement specifically between the preparation Lstat and
	// real nonblocking open, rather than only a preexisting FIFO.
	x := pipelineFixture(t, "replace-with-fifo.bin", 5)
	source, err := prepareSendSourceWith(t.Context(), x, func(path string) (*os.File, error) {
		if err := os.Remove(path); err != nil {
			return nil, err
		}
		if err := unix.Mkfifo(path, 0600); err != nil {
			return nil, err
		}
		return openLookaheadSource(path)
	}, true)
	if err == nil {
		source.file.Close()
		t.Fatal("source swapped to FIFO during open was accepted")
	}
	target := filepath.Join(filepath.Dir(path), "real")
	if err := os.WriteFile(target, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	link := target + "-symlink"
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if f, err := openLookaheadSource(link); err == nil {
		f.Close()
		t.Fatal("lookahead followed symlink")
	}
}
