//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// newProcessGroup puts cmd in its own process group, so stopping it also stops
// what it started (a server a shell or `go run` launched).
func newProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func terminateGroup(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
func killGroup(cmd *exec.Cmd)      { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
