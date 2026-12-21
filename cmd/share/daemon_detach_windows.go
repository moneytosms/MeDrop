package main

import (
	"os/exec"
	"syscall"
)

func detachDaemon(cmd *exec.Cmd) error {
	const detachedProcess = 0x8
	const createNewProcessGroup = 0x200
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | createNewProcessGroup}
	return nil
}
