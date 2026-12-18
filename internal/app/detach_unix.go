//go:build !windows

package app

import (
	"os/exec"
	"syscall"
)

// detach starts cmd in a session of its own, so it outlives its parent and
// the terminal it ran in.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
