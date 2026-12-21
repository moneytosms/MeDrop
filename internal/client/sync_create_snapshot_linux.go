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

var errFreezeReviewedCreate = errors.New("could not freeze the selected regular file; no file was sent")

func openReviewedCreateSource(dir string) (int, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return -1, errFreezeReviewedCreate
	}
	root, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, errFreezeReviewedCreate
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
		return -1, errFreezeReviewedCreate
	}
	return parent, nil
}

func FreezeReviewedCreateFile(dir, name string, size int64) ([]byte, error) {
	parent, err := openReviewedCreateSource(dir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(parent)
	return freezeReviewedCreateAt(parent, name, size)
}

// FreezeReviewedCreateBatch reads every listed file below the same held
// directory. The resulting bytes are immutable for review; ordinary changes
// after the snapshot do not change the uploaded bytes.
func FreezeReviewedCreateBatch(dir string, names []string, sizes []int64) ([][]byte, error) {
	if len(names) != len(sizes) || len(names) < 2 || len(names) > MaxReviewedCreateBatchItems {
		return nil, errFreezeReviewedCreate
	}
	left := int64(MaxReviewedCreateBytes)
	seen := make(map[string]bool, len(names))
	for i, name := range names {
		if seen[name] || !reviewedSnapshotEntry(name, sizes[i]) || sizes[i] > left {
			return nil, errFreezeReviewedCreate
		}
		seen[name] = true
		left -= sizes[i]
	}
	parent, err := openReviewedCreateSource(dir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(parent)
	out := make([][]byte, 0, len(names))
	for i, name := range names {
		data, err := freezeReviewedCreateAt(parent, name, sizes[i])
		if err != nil {
			for _, data := range out {
				clear(data)
			}
			return nil, err
		}
		out = append(out, data)
	}
	return out, nil
}

func reviewedSnapshotEntry(name string, size int64) bool {
	return filepath.Base(name) == name && name != "" && name != "." && name != ".." &&
		size >= 0 && size <= MaxReviewedCreateBytes
}

func freezeReviewedCreateAt(parent int, name string, size int64) ([]byte, error) {
	if !reviewedSnapshotEntry(name, size) {
		return nil, errFreezeReviewedCreate
	}
	fd, err := unix.Openat(parent, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errFreezeReviewedCreate
	}
	selected := os.NewFile(uintptr(fd), "selected file")
	defer selected.Close()
	st, err := selected.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != size {
		return nil, errFreezeReviewedCreate
	}
	// Reopen the held, verified inode, not the mutable filesystem path.
	readFD, err := unix.Open("/proc/self/fd/"+strconv.Itoa(fd), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errFreezeReviewedCreate
	}
	f := os.NewFile(uintptr(readFD), "review snapshot source")
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) || opened.Size() != size || !opened.ModTime().Equal(st.ModTime()) {
		return nil, errFreezeReviewedCreate
	}
	data := make([]byte, int(size))
	if _, err = io.ReadFull(f, data); err != nil {
		clear(data)
		return nil, errFreezeReviewedCreate
	}
	var probe [1]byte
	n, readErr := f.Read(probe[:])
	end, err := f.Stat()
	if n != 0 || readErr != io.EOF || err != nil || end.Size() != size || !end.ModTime().Equal(st.ModTime()) {
		clear(data)
		return nil, errFreezeReviewedCreate
	}
	return data, nil
}
