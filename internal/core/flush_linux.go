package core

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// Above this many files, flushing the filesystem is quicker than each file.
const flushAllFrom = 16

// syncTogether flushes the files. For many of them it first flushes each
// filesystem once, which leaves their own flush nothing to do but report
// errors: before Linux 5.8 syncfs does not.
func syncTogether(files []*os.File) error {
	if len(files) >= flushAllFrom {
		done := map[uint64]bool{}
		for _, f := range files {
			info, err := f.Stat()
			if err != nil {
				return err
			}
			device := uint64(info.Sys().(*syscall.Stat_t).Dev)
			if done[device] {
				continue
			}
			if err := unix.Syncfs(int(f.Fd())); err != nil {
				return err
			}
			done[device] = true
		}
	}
	return syncEach(files, (*os.File).Sync)
}

// startFlush asks for written bytes to go to the drive now, without waiting,
// so that little is left to do when the file is complete.
func startFlush(f *os.File, offset, n int64) {
	_ = unix.SyncFileRange(int(f.Fd()), offset, n, unix.SYNC_FILE_RANGE_WRITE)
}
