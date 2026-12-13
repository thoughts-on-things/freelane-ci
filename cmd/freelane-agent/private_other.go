//go:build !windows

package main

import "os"

// privateDir creates dir for the agent's settings, credential and jobs, where
// only this user can read or change them.
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}
