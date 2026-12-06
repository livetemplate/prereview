//go:build windows

package execrun

import (
	"os/exec"
	"syscall"
)

// detach starts cmd in a process group of its own, so a Ctrl-C meant for exec
// does not reach it.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
