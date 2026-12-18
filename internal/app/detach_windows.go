package app

import (
	"os/exec"
	"syscall"
)

// detach starts cmd without a console and in a process group of its own,
// so it outlives its parent.
func detach(cmd *exec.Cmd) {
	const detachedProcess, newProcessGroup = 0x00000008, 0x00000200
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | newProcessGroup, HideWindow: true}
}
