//go:build linux || darwin || android || freebsd || openbsd || netbsd || dragonfly

package core

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

const lookaheadSupported = true

// Speculative opens must not follow a substituted final symlink or block on a
// substituted FIFO. The descriptor is checked against the original Lstat
// before hashing. This does not make parent paths immutable.
func openLookaheadSource(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		unix.Close(fd)
		return nil, errors.New("source descriptor unavailable")
	}
	return f, nil
}
