//go:build linux && !android && metadata_android_publish

package core

import (
	"os"

	"golang.org/x/sys/unix"
)

// Host-only fixture selecting the Android policy and exact rooted descriptor
// path while exercising Linux's atomic no-replace primitive.
func platformReceivePublicationAvailable() bool { return true }

func platformReceiveRenameAbsent(oldDir *os.File, oldName string, newDir *os.File, newName string) error {
	return unix.Renameat2(int(oldDir.Fd()), oldName, int(newDir.Fd()), newName, unix.RENAME_NOREPLACE)
}
