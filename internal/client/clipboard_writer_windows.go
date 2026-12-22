package client

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Load system DLLs only. No subprocess, shell, clipboard content read or
// payload argument. Clipboard writes use CF_UNICODETEXT and transfer ownership
// of a movable global allocation only after SetClipboardData succeeds.
// https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setclipboarddata
// https://learn.microsoft.com/windows/win32/services/interactive-services
var (
	clipboardUser32   = windows.NewLazySystemDLL("user32.dll")
	clipboardKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	clipboardNTDLL    = windows.NewLazySystemDLL("ntdll.dll")
	winWindowStation  = clipboardUser32.NewProc("GetProcessWindowStation")
	winObjectInfo     = clipboardUser32.NewProc("GetUserObjectInformationW")
	winThreadDesktop  = clipboardUser32.NewProc("GetThreadDesktop")
	winInputDesktop   = clipboardUser32.NewProc("OpenInputDesktop")
	winCloseDesktop   = clipboardUser32.NewProc("CloseDesktop")
	winActiveSession  = clipboardKernel32.NewProc("WTSGetActiveConsoleSessionId")
	winCreateWindow   = clipboardUser32.NewProc("CreateWindowExW")
	winDestroyWindow  = clipboardUser32.NewProc("DestroyWindow")
	winOpenClipboard  = clipboardUser32.NewProc("OpenClipboard")
	winEmptyClipboard = clipboardUser32.NewProc("EmptyClipboard")
	winSetClipboard   = clipboardUser32.NewProc("SetClipboardData")
	winCloseClipboard = clipboardUser32.NewProc("CloseClipboard")
	winGlobalAlloc    = clipboardKernel32.NewProc("GlobalAlloc")
	winGlobalLock     = clipboardKernel32.NewProc("GlobalLock")
	winGlobalUnlock   = clipboardKernel32.NewProc("GlobalUnlock")
	winGlobalFree     = clipboardKernel32.NewProc("GlobalFree")
	winCopyMemory     = clipboardNTDLL.NewProc("RtlMoveMemory")
)
var errWindowsClipboard = errors.New("Windows clipboard write unavailable or unconfirmed")

func windowsClipboardDesktopName(handle uintptr) string {
	var buf [256]uint16
	var needed uint32
	r, _, _ := winObjectInfo.Call(handle, 2, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Sizeof(buf)), uintptr(unsafe.Pointer(&needed))) // UOI_NAME
	if r == 0 || needed == 0 || needed > uint32(unsafe.Sizeof(buf)) {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}
func windowsClipboardSession() bool {
	// Only the active local physical console, never session zero, services,
	// disconnected/SSH/RDP contexts or a locked secure desktop.
	active, _, _ := winActiveSession.Call()
	var session uint32
	if uint32(active) == 0xffffffff || windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session) != nil || session == 0 || session != uint32(active) {
		return false
	}
	station, _, _ := winWindowStation.Call()
	if station == 0 {
		return false
	}
	var flags [3]uint32
	var needed uint32
	ok, _, _ := winObjectInfo.Call(station, 1, uintptr(unsafe.Pointer(&flags[0])), uintptr(unsafe.Sizeof(flags)), uintptr(unsafe.Pointer(&needed))) // UOI_FLAGS
	if ok == 0 || flags[2]&1 == 0 {
		return false
	} // WSF_VISIBLE
	thread, _, _ := winThreadDesktop.Call(uintptr(windows.GetCurrentThreadId()))
	if thread == 0 || !strings.EqualFold(windowsClipboardDesktopName(thread), "Default") {
		return false
	}
	input, _, _ := winInputDesktop.Call(0, 0, 1) // DESKTOP_READOBJECTS
	if input == 0 {
		return false
	}
	defer winCloseDesktop.Call(input)
	return strings.EqualFold(windowsClipboardDesktopName(input), "Default")
}
func preflightNativeClipboardWriter() (ClipboardTextWriter, error) {
	// Resolve all symbols without opening or reading the clipboard before any
	// remote offer is consumed.
	for _, p := range []*windows.LazyProc{winWindowStation, winObjectInfo, winThreadDesktop, winInputDesktop, winCloseDesktop, winActiveSession, winCreateWindow, winDestroyWindow, winOpenClipboard, winEmptyClipboard, winSetClipboard, winCloseClipboard, winGlobalAlloc, winGlobalLock, winGlobalUnlock, winGlobalFree, winCopyMemory} {
		if p.Find() != nil {
			return nil, errWindowsClipboard
		}
	}
	runtime.LockOSThread()
	ok := windowsClipboardSession()
	runtime.UnlockOSThread()
	if !ok {
		return nil, errWindowsClipboard
	}
	return writeWindowsClipboardText, nil
}
func writeWindowsClipboardText(ctx context.Context, text string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if e := validateClipboardWriterText(text); e != nil {
		return e
	}
	units, e := windows.UTF16FromString(text)
	if e != nil {
		return errWindowsClipboard
	}
	defer clear(units)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !windowsClipboardSession() {
		return errWindowsClipboard
	}
	// Allocate and fill before clearing the current clipboard.
	bytes := uintptr(len(units) * 2)
	mem, _, _ := winGlobalAlloc.Call(2, bytes) // GMEM_MOVEABLE
	if mem == 0 {
		return errWindowsClipboard
	}
	owned := true
	defer func() {
		if owned {
			winGlobalFree.Call(mem)
		}
	}()
	dst, _, _ := winGlobalLock.Call(mem)
	if dst == 0 {
		return errWindowsClipboard
	}
	winCopyMemory.Call(dst, uintptr(unsafe.Pointer(&units[0])), bytes)
	runtime.KeepAlive(units)
	unlocked, _, unlockErr := winGlobalUnlock.Call(mem)
	if unlocked == 0 && unlockErr != nil && !errors.Is(unlockErr, windows.ERROR_SUCCESS) {
		return errWindowsClipboard
	}
	// A hidden message-only system-class window satisfies the non-NULL owner
	// requirement; no UI is shown and no delayed rendering is registered.
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, _ := winCreateWindow.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0) // HWND_MESSAGE
	if hwnd == 0 {
		return errWindowsClipboard
	}
	defer winDestroyWindow.Call(hwnd)
	if ctx.Err() != nil || !windowsClipboardSession() {
		return errWindowsClipboard
	}
	opened, _, _ := winOpenClipboard.Call(hwnd)
	if opened == 0 {
		return errWindowsClipboard
	}
	defer func() {
		if opened != 0 {
			winCloseClipboard.Call()
		}
	}()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	empty, _, _ := winEmptyClipboard.Call()
	if empty == 0 {
		return errWindowsClipboard
	}
	result, _, _ := winSetClipboard.Call(13, mem) // CF_UNICODETEXT
	if result == 0 {
		return errWindowsClipboard
	}
	owned = false
	closed, _, _ := winCloseClipboard.Call()
	if closed == 0 {
		return errWindowsClipboard
	}
	opened = 0
	return nil
}
