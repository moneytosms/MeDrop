package core

import (
	"os"
	"syscall"
	"unsafe"
)

func lockState(path string) (func(), error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	var o syscall.Overlapped
	lp := syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
	r, _, e := lp.Call(f.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&o)))
	if r == 0 {
		f.Close()
		return nil, e
	}
	return func() { f.Close() }, nil
}
