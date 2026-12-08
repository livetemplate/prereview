//go:build !windows

package execrun

import (
	"os/exec"
	"syscall"
)

// Detach puts cmd in a session of its own, so it keeps running when the
// terminal or agent that started exec goes away.
func Detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// killsTree makes cancelling cmd end everything it started, not only the
// shell: a test runner left alive would keep the output open and the wait
// with it.
func killsTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
