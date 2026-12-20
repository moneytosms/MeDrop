//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package core

import (
	"os"
	"syscall"
)

func lockState(path string) (func(), error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if e != nil {
		f.Close()
		return nil, e
	}
	return func() { f.Close() }, nil
}
