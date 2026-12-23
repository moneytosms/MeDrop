//go:build android && cgo

package core

/*
#cgo LDFLAGS: -ldl
#include <android/api-level.h>
#include <dlfcn.h>
#include <errno.h>
#include <stdlib.h>

typedef int (*receive_renameat2_fn)(int, const char *, int, const char *, unsigned);

// renameat2 is a public Bionic API only since API 30. Never invoke its raw
// syscall on older devices, where seccomp can terminate the app.
static int receive_rename_available(void) {
	return android_get_device_api_level() >= 30 &&
		dlsym(RTLD_DEFAULT, "renameat2") != NULL;
}

static int receive_rename_noreplace(int old_dir, const char *old_name,
		int new_dir, const char *new_name) {
	if (android_get_device_api_level() < 30) return ENOSYS;
	receive_renameat2_fn op = (receive_renameat2_fn)dlsym(RTLD_DEFAULT, "renameat2");
	if (op == NULL) return ENOSYS;
	// Linux RENAME_NOREPLACE = 1. This public libc function either
	// performs the atomic no-replacement operation or returns an error.
	if (op(old_dir, old_name, new_dir, new_name, 1U) == -1) return errno;
	return 0;
}
*/
import "C"

import (
	"os"
	"syscall"
	"unsafe"
)

func platformReceivePublicationAvailable() bool {
	return androidPublicationAPIAvailable(int(C.android_get_device_api_level()), C.receive_rename_available() != 0)
}

func platformReceiveRenameAbsent(oldDir *os.File, oldName string, newDir *os.File, newName string) error {
	oldCString := C.CString(oldName)
	defer C.free(unsafe.Pointer(oldCString))
	newCString := C.CString(newName)
	defer C.free(unsafe.Pointer(newCString))
	if errno := C.receive_rename_noreplace(C.int(oldDir.Fd()), oldCString, C.int(newDir.Fd()), newCString); errno != 0 {
		return os.NewSyscallError("renameat2", syscall.Errno(errno))
	}
	return nil
}
