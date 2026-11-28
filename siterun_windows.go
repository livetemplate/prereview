//go:build windows

package main

import "os/exec"

func newProcessGroup(*exec.Cmd)    {}
func terminateGroup(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
func killGroup(cmd *exec.Cmd)      { _ = cmd.Process.Kill() }
