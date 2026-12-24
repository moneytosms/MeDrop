//go:build darwin && !ios

package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const guardedCreateSupported = true

var errDarwinCreateUnavailable = errGuardedCreateUnsupported

const darwinDirectoryFlags = unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_RDONLY | unix.O_NOFOLLOW

// Resolve every component through a held no-follow directory descriptor.
// A final O_NOFOLLOW alone would permit symlinked ancestors.
func openGuardedCreateDir(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return nil, errDarwinCreateUnavailable
	}
	fd, err := unix.Open("/", darwinDirectoryFlags, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" || part == "." || part == ".." {
			unix.Close(fd)
			return nil, errDarwinCreateUnavailable
		}
		next, err := unix.Openat(fd, part, darwinDirectoryFlags, 0)
		unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), path), nil
}

func guardedCreateAbsent(dir *os.File, name string) bool {
	if !reviewCreateBasename(name) {
		return false
	}
	var st unix.Stat_t
	return errors.Is(unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
}

func isDarwinAPFS(fd int) bool {
	var st unix.Statfs_t
	return unix.Fstatfs(fd, &st) == nil && bytes.Equal(bytes.TrimRight(st.Fstypename[:], "\x00"), []byte("apfs"))
}

func darwinSameObject(a, b unix.Stat_t) bool { return a.Dev == b.Dev && a.Ino == b.Ino }

// Case-insensitive APFS and firmlinks can make lexical prefix comparisons
// inadequate. Inspect actual directory identities, climbing via held fds.
func darwinContainsDirectory(ancestor, child *os.File) (bool, error) {
	var want unix.Stat_t
	if err := unix.Fstat(int(ancestor.Fd()), &want); err != nil {
		return false, err
	}
	fd, err := unix.Openat(int(child.Fd()), ".", darwinDirectoryFlags, 0)
	if err != nil {
		return false, err
	}
	defer func() { unix.Close(fd) }()
	for range 128 {
		var cur, parent unix.Stat_t
		if err := unix.Fstat(fd, &cur); err != nil {
			return false, err
		}
		if darwinSameObject(want, cur) {
			return true, nil
		}
		next, err := unix.Openat(fd, "..", darwinDirectoryFlags, 0)
		if err != nil {
			return false, err
		}
		if err = unix.Fstat(next, &parent); err != nil {
			unix.Close(next)
			return false, err
		}
		if darwinSameObject(cur, parent) {
			unix.Close(next)
			return false, nil
		}
		unix.Close(fd)
		fd = next
	}
	return false, errDarwinCreateUnavailable
}

func darwinPrivateDir(fd int) bool {
	var st unix.Stat_t
	return unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR && st.Mode&07777 == 0700 && st.Uid == uint32(os.Geteuid())
}

func (d *daemon) validateGuardedCreateRoot(dir *os.File) error {
	if d.root == nil {
		return errDarwinCreateUnavailable
	}
	state, err := d.root.Open(".")
	if err != nil {
		return err
	}
	defer state.Close()
	var a, b unix.Stat_t
	if !darwinPrivateDir(int(state.Fd())) || unix.Fstat(int(state.Fd()), &a) != nil || unix.Fstat(int(dir.Fd()), &b) != nil ||
		a.Dev != b.Dev || !isDarwinAPFS(int(state.Fd())) || !isDarwinAPFS(int(dir.Fd())) {
		return errDarwinCreateUnavailable
	}
	overlap, err := darwinContainsDirectory(state, dir)
	if err != nil || overlap {
		return errDarwinCreateUnavailable
	}
	overlap, err = darwinContainsDirectory(dir, state)
	if err != nil || overlap {
		return errDarwinCreateUnavailable
	}
	return nil
}

func darwinStageMetadata(fd int, links uint16) (unix.Stat_t, error) {
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 ||
		st.Uid != uint32(os.Geteuid()) || st.Nlink != links || st.Flags != 0 {
		return st, errDarwinCreateUnavailable
	}
	// macOS adds com.apple.provenance to newly-created files. clonefile copies
	// extended attributes, so accept that OS-managed attribute and no others.
	// CLONE_ACL is deliberately not requested.
	n, err := unix.Flistxattr(fd, nil)
	if err != nil {
		return st, errDarwinCreateUnavailable
	}
	if n != 0 {
		if n != len("com.apple.provenance\x00") {
			return st, errDarwinCreateUnavailable
		}
		names := make([]byte, n)
		got, err := unix.Flistxattr(fd, names)
		if err != nil || got != n || !bytes.Equal(names, []byte("com.apple.provenance\x00")) {
			return st, errDarwinCreateUnavailable
		}
	}
	return st, nil
}

func (d *daemon) stageGuardedCreate(dir *os.File) (*os.File, error) {
	if err := d.validateGuardedCreateRoot(dir); err != nil {
		return nil, err
	}
	state, err := d.root.Open(".")
	if err != nil {
		return nil, err
	}
	defer state.Close()
	partial, err := unix.Openat(int(state.Fd()), ".partial", darwinDirectoryFlags, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(partial)
	var p, target unix.Stat_t
	if !darwinPrivateDir(partial) || unix.Fstat(partial, &p) != nil || unix.Fstat(int(dir.Fd()), &target) != nil ||
		p.Dev != target.Dev || !isDarwinAPFS(partial) {
		return nil, errDarwinCreateUnavailable
	}
	// Under the established daemon-private state trust boundary, allocate a
	// fresh exclusive file, verify its exact inode, and unlink before writing
	// any received bytes. Never stage or unlink in a user-granted directory.
	// A same-user process with access to the private state is outside this
	// boundary and can already manipulate the daemon's identity and receipts.
	name := ".guarded-create-" + random()
	fd, err := unix.Openat(partial, name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			unix.Close(fd)
		}
	}()
	if err := unix.Fchmod(fd, 0600); err != nil {
		return nil, err
	}
	opened, err := darwinStageMetadata(fd, 1)
	var pathStat unix.Stat_t
	if err != nil || unix.Fstatat(partial, name, &pathStat, unix.AT_SYMLINK_NOFOLLOW) != nil || !darwinSameObject(opened, pathStat) {
		return nil, errDarwinCreateUnavailable
	}
	if err := unix.Unlinkat(partial, name, 0); err != nil {
		return nil, err
	}
	if _, err := darwinStageMetadata(fd, 0); err != nil {
		return nil, err
	}
	success = true
	return os.NewFile(uintptr(fd), "anonymous private reviewed sync file"), nil
}

func linkGuardedCreate(stage, dir *os.File, name string) error {
	if !reviewCreateBasename(name) {
		return errDarwinCreateUnavailable
	}
	source, err := darwinStageMetadata(int(stage.Fd()), 0)
	var target unix.Stat_t
	if err != nil || unix.Fstat(int(dir.Fd()), &target) != nil || source.Dev != target.Dev || !isDarwinAPFS(int(dir.Fd())) {
		return errDarwinCreateUnavailable
	}
	// Apple's fclonefileat uses the actual open source fd, creates an atomic
	// COW clone only if the destination does not exist, and fails EXDEV/ENOTSUP
	// when unavailable. Never resolve a staging path, use rename, or fall back
	// to partial publication. Source mode is 0600; owner and destination ACL
	// follow creation semantics, with source ACL and unexpected xattrs excluded.
	err = unix.Fclonefileat(int(stage.Fd()), int(dir.Fd()), name, unix.CLONE_NOOWNERCOPY)
	if errors.Is(err, unix.EXDEV) || errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.ENOSYS) {
		return errGuardedCreateUnsupported
	}
	return err
}
