package tart

import "os/exec"

// detach does nothing: Tart runs only on macOS.
func detach(*exec.Cmd) {}
