//go:build !windows

package tart

import (
	"os/exec"
	"syscall"
)

// detach puts cmd in a session of its own, so stopping the agent leaves the
// VM running for the next agent to adopt.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
