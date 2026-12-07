//go:build windows

package execrun

import (
	"os/exec"
	"strconv"
	"syscall"
)

// Detach starts cmd in a process group of its own, so a Ctrl-C meant for exec
// does not reach it.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// killsTree makes cancelling cmd end everything it started, not only the
// shell.
func killsTree(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	}
}
