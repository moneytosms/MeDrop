//go:build linux && !android

package core

import (
	"errors"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

const guardedCreateSupported = true

func openGuardedCreateDir(path string) (*os.File, error) {
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{
		Flags:   unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_RDONLY,
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS,
	})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func guardedCreateAbsent(dir *os.File, name string) bool {
	var st unix.Stat_t
	return errors.Is(unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
}

func stageGuardedCreate(dir *os.File) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), ".", unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), "anonymous reviewed sync file"), nil
}

func linkGuardedCreate(stage, dir *os.File, name string) error {
	// Without CAP_DAC_READ_SEARCH, Linux supports the descriptor source
	// through procfs. There is no fallback to a mutable staging pathname.
	return unix.Linkat(unix.AT_FDCWD, "/proc/self/fd/"+strconv.FormatUint(uint64(stage.Fd()), 10), int(dir.Fd()), name, unix.AT_SYMLINK_FOLLOW)
}

func (d *daemon) validateGuardedCreateRoot(*os.File) error          { return nil }
func (d *daemon) stageGuardedCreate(dir *os.File) (*os.File, error) { return stageGuardedCreate(dir) }
