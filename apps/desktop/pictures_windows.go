//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

const spiGetDeskWallpaper = 0x0073

var procSystemParametersInfoW = syscall.NewLazyDLL("user32.dll").NewProc("SystemParametersInfoW")

func init() {
	platformWallpaperPath = windowsWallpaperPath
}

func windowsWallpaperPath() string {
	buf := make([]uint16, 1024)
	r, _, _ := procSystemParametersInfoW.Call(
		uintptr(spiGetDeskWallpaper),
		uintptr(len(buf)),
		uintptr(unsafe.Pointer(&buf[0])),
		0,
	)
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
