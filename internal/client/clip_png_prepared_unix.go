//go:build darwin || android || freebsd || openbsd || netbsd || dragonfly

package client

import (
	"golang.org/x/sys/unix"
	"os"
)

func freezeClipboardPNG(path string, before os.FileInfo) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errPreparedPNG
	}
	f := os.NewFile(uintptr(fd), "selected PNG")
	if f == nil {
		unix.Close(fd)
		return nil, errPreparedPNG
	}
	return readPreparedPNG(f, before)
}
