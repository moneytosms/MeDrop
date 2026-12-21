//go:build !unix && !windows

package main

import (
	"errors"
	"os/exec"
)

func detachDaemon(_ *exec.Cmd) error {
	return errors.New("background startup is unavailable on this platform; use --foreground")
}
