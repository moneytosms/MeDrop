package core

import (
	"io/fs"
	"runtime"
)

// Windows Go FileMode reflects the DOS read-only flag, not NTFS ACLs or
// POSIX owner/group/other permissions. Compare only what the OS reports.
// Windows identity-file ACLs require separate platform-specific verification.
func observedModeMatches(actual, requested fs.FileMode) bool {
	if runtime.GOOS == "windows" {
		return actual&0200 == requested&0200
	}
	return actual.Perm() == requested.Perm()
}
