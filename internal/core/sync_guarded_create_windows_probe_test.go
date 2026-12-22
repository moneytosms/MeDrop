//go:build windows

package core

// These are isolated feasibility fixtures, not production implementations.
// Native success does not establish safety against a concurrent reparse
// mutation of an approved directory or platform-specific namespace aliases.

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func probeWindowsRelativeOpen(root windows.Handle, name string, access, share, disposition, options uint32) (windows.Handle, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "\\/:") {
		return windows.InvalidHandle, os.ErrInvalid
	}
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return windows.InvalidHandle, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: root, ObjectName: objectName, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access, &oa, &iosb, nil, windows.FILE_ATTRIBUTE_NORMAL, share, disposition, options|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	runtime.KeepAlive(objectName)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return h, nil
}

func probeWindowsDirectory(root windows.Handle, name string) (windows.Handle, error) {
	// Single-component open with FILE_OPEN_REPARSE_POINT, then inspect the
	// opened object; don't rely on an ambiguous DIRECTORY_FILE flag combination.
	h, err := probeWindowsRelativeOpen(root, name, windows.FILE_TRAVERSE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_OPEN, 0)
	if err != nil {
		return windows.InvalidHandle, err
	}
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		windows.CloseHandle(h)
		return windows.InvalidHandle, os.ErrInvalid
	}
	return h, nil
}

type probeWindowsRenameInformation struct {
	ReplaceIfExists uint32
	RootDirectory   windows.Handle
	FileNameLength  uint32
	FileName        [1]uint16
}

func probeWindowsRenameNoReplace(file, dest windows.Handle, name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "\\/:") {
		return os.ErrInvalid
	}
	units, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	units = units[:len(units)-1]
	var layout probeWindowsRenameInformation
	// The documented native structure is pointer-sized and aligned. Supply
	// full header plus enough UTF-16 storage, with byte length excluding NUL.
	buffer := make([]byte, int(unsafe.Sizeof(layout))+2*len(units))
	typed := (*probeWindowsRenameInformation)(unsafe.Pointer(&buffer[0]))
	typed.RootDirectory = dest
	typed.ReplaceIfExists = 0
	typed.FileNameLength = uint32(len(units) * 2)
	copy(unsafe.Slice(&typed.FileName[0], len(units)), units)
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtSetInformationFile(file, &iosb, &buffer[0], uint32(len(buffer)), windows.FileRenameInformation)
	runtime.KeepAlive(buffer)
	return err
}

func probeWindowsFixtureRoot(t *testing.T, path string) windows.Handle {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// This absolute path is a freshly allocated test-owned directory, not a
	// process-approved receiver path. Production absolute anchoring is unsolved.
	h, err := windows.CreateFile(p, windows.FILE_TRAVERSE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(h) })
	var name [32]uint16
	if err = windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &name[0], uint32(len(name))); err != nil {
		t.Fatal(err)
	}
	if windows.UTF16ToString(name[:]) != "NTFS" {
		t.Fatal("opt-in fixture requires local NTFS; no primitive support established")
	}
	return h
}

func TestWindowsGuardedCreateProductionUnavailable(t *testing.T) {
	if guardedCreateSupported {
		t.Fatal("production Windows reviewed create must remain unsupported")
	}
}

func requireWindowsGuardedProbe(t *testing.T) {
	t.Helper()
	if os.Getenv("DEVICE_SHARE_WINDOWS_GUARDED_PROBE") != "1" {
		t.Skip("explicit Windows guarded-create feasibility probe opt-in required")
	}
}

func TestWindowsGuardedCreateHeldRenameFeasibility(t *testing.T) {
	requireWindowsGuardedProbe(t)
	base := t.TempDir()
	for _, name := range []string{"stage", "approved"} {
		if err := os.Mkdir(filepath.Join(base, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	root := probeWindowsFixtureRoot(t, base)
	stageDir, err := probeWindowsDirectory(root, "stage")
	if err != nil {
		t.Fatal("relative no-follow directory open:", err)
	}
	defer windows.CloseHandle(stageDir)
	destDir, err := probeWindowsDirectory(root, "approved")
	if err != nil {
		t.Fatal("relative approved directory open:", err)
	}
	defer windows.CloseHandle(destDir)
	// The stage is a new exact regular file held with share access zero. Other
	// processes cannot open this file for data write/delete while it is held.
	handle, err := probeWindowsRelativeOpen(stageDir, "fresh", windows.FILE_GENERIC_READ|windows.FILE_GENERIC_WRITE|windows.DELETE, 0, windows.FILE_CREATE, windows.FILE_NON_DIRECTORY_FILE)
	if err != nil {
		t.Fatal("exclusive stage:", err)
	}
	stage := os.NewFile(uintptr(handle), "isolated Windows test staging handle")
	defer stage.Close()
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(handle, &info); err != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || info.NumberOfLinks != 1 {
		t.Fatalf("stage identity not a new regular file: %+v %v", info, err)
	}
	const payload = "exact verified fixture bytes"
	if _, err = stage.WriteString(payload); err != nil {
		t.Fatal(err)
	}
	if err = stage.Sync(); err != nil {
		t.Fatal(err)
	}
	for _, access := range []uint32{windows.FILE_GENERIC_WRITE, windows.DELETE} {
		h, err := probeWindowsRelativeOpen(stageDir, "fresh", access|windows.SYNCHRONIZE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN, 0)
		if err == nil {
			windows.CloseHandle(h)
			t.Fatal("exclusive held stage permitted another data write/delete handle")
		}
	}
	destination := filepath.Join(base, "approved")
	mustWriteFile(t, filepath.Join(destination, "collision"), "existing")
	if err = probeWindowsRenameNoReplace(handle, destDir, "collision"); err == nil {
		t.Fatal("no-replace rename replaced existing file")
	}
	got, err := os.ReadFile(filepath.Join(destination, "collision"))
	if err != nil || string(got) != "existing" {
		t.Fatalf("existing bytes changed: %q %v", got, err)
	}
	if err = probeWindowsRenameNoReplace(handle, destDir, "created"); err != nil {
		t.Fatal("held descriptor no-replace relative rename:", err)
	}
	if err = stage.Close(); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(filepath.Join(destination, "created"))
	if err != nil || string(got) != payload {
		t.Fatalf("published bytes differ: %q %v", got, err)
	}
	if _, err = os.Lstat(filepath.Join(base, "stage", "fresh")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected source pathname: %v", err)
	}
}

func TestWindowsGuardedCreateRejectsReparseEntryFeasibility(t *testing.T) {
	requireWindowsGuardedProbe(t)
	base := t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "real"), 0700); err != nil {
		t.Fatal(err)
	}
	// Windows symlink creation may require developer mode/privilege. Do not
	// claim this subtest passed on a host that cannot create the fixture.
	if err := os.Symlink(filepath.Join(base, "real"), filepath.Join(base, "alias")); err != nil {
		t.Fatalf("opt-in reparse fixture symlink unavailable: %v", err)
	}
	root := probeWindowsFixtureRoot(t, base)
	if h, err := probeWindowsDirectory(root, "alias"); err == nil {
		windows.CloseHandle(h)
		t.Fatal("relative no-follow probe accepted reparse entry")
	}
	h, err := probeWindowsDirectory(root, "real")
	if err != nil {
		t.Fatal(err)
	}
	windows.CloseHandle(h)
}
