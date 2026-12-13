package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const serviceStarts = "it starts whenever you log in"

var logHint = "~/Library/Logs/Freelane/agent.log"

func plistPath() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", serviceName+".plist"), err
}

func installService(dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path, err := plistPath()
	if err != nil {
		return err
	}
	log := filepath.Join(home, "Library", "Logs", "Freelane", "agent.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(launchdPlist(exe, serviceArgs(dir, log))), 0o644); err != nil {
		return err
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	_ = exec.Command("launchctl", "bootout", domain+"/"+serviceName).Run() // not loaded yet
	// bootout returns before the old agent has exited, and bootstrap fails
	// until it has, so try for a few seconds.
	var out []byte
	for try := 0; try < 10; try++ {
		if out, err = exec.Command("launchctl", "bootstrap", domain, path).CombinedOutput(); err == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("launchctl bootstrap: %w: %s", err, out)
}

func uninstallService() error {
	path, err := plistPath()
	if err != nil {
		return err
	}
	_ = exec.Command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), serviceName)).Run()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func runAsService(ctx context.Context, serve func(context.Context) error) error { return serve(ctx) }
