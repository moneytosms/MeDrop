//go:build windows

package client

import (
	"golang.org/x/sys/windows"
	"os"
	"strings"
)

func freezeClipboardPNG(path string, before os.FileInfo) ([]byte, error) {
	// A local file only; don't open named pipes, device namespaces or UNC paths.
	if strings.HasPrefix(path, `\\`) {
		return nil, errPreparedPNG
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, errPreparedPNG
	}
	h, err := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, errPreparedPNG
	}
	f := os.NewFile(uintptr(h), "selected PNG")
	if f == nil {
		windows.CloseHandle(h)
		return nil, errPreparedPNG
	}
	return readPreparedPNG(f, before)
}
