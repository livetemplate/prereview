//go:build !windows

package execrun

import (
	"os/exec"
	"syscall"
)

// Detach puts cmd in a session of its own, so it keeps running when the
// terminal or agent that started exec goes away.
func Detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
