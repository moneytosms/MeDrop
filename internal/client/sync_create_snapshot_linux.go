//go:build linux && !android

package client

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func FreezeReviewedCreateFile(dir, name string, size int64) ([]byte, error) {
	const failure = "could not freeze the selected regular file; no file was sent"
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || filepath.Base(name) != name ||
		name == "" || name == "." || name == ".." || size < 0 || size > MaxReviewedCreateBytes {
		return nil, errors.New(failure)
	}
	root, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New(failure)
	}
	defer unix.Close(root)
	rel := strings.TrimPrefix(dir, "/")
	if rel == "" {
		rel = "."
	}
	parent, err := unix.Openat2(root, rel, &unix.OpenHow{
		Flags: unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, errors.New(failure)
	}
	defer unix.Close(parent)
	fd, err := unix.Openat(parent, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New(failure)
	}
	selected := os.NewFile(uintptr(fd), "selected file")
	defer selected.Close()
	st, err := selected.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != size {
		return nil, errors.New(failure)
	}
	// Reopen the held, verified inode, not the mutable filesystem path.
	readFD, err := unix.Open("/proc/self/fd/"+strconv.Itoa(fd), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New(failure)
	}
	f := os.NewFile(uintptr(readFD), "review snapshot source")
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) || opened.Size() != size || !opened.ModTime().Equal(st.ModTime()) {
		return nil, errors.New(failure)
	}
	data := make([]byte, int(size))
	if _, err = io.ReadFull(f, data); err != nil {
		clear(data)
		return nil, errors.New(failure)
	}
	var probe [1]byte
	n, readErr := f.Read(probe[:])
	end, err := f.Stat()
	if n != 0 || readErr != io.EOF || err != nil || end.Size() != size || !end.ModTime().Equal(st.ModTime()) {
		clear(data)
		return nil, errors.New(failure)
	}
	return data, nil
}
