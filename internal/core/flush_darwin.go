package core

import (
	"os"
	"syscall"
)

// syncTogether hands every file to its drive, then asks each drive once to
// empty its cache. File.Sync does that second, slow step (F_FULLFSYNC).
func syncTogether(files []*os.File) error {
	drives := map[int32]*os.File{}
	for _, f := range files {
		info, err := f.Stat()
		if err != nil {
			return err
		}
		drives[info.Sys().(*syscall.Stat_t).Dev] = f
	}
	if err := syncEach(files, func(f *os.File) error { return syscall.Fsync(int(f.Fd())) }); err != nil {
		return err
	}
	for _, f := range drives {
		if err := f.Sync(); err != nil {
			return err
		}
	}
	return nil
}

func startFlush(*os.File, int64, int64) {}
