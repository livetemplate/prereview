//go:build !windows

package execrun

import (
	"os/exec"
	"syscall"
)

// detach puts cmd in a session of its own, so it keeps running when the
// terminal or agent that started exec goes away.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
