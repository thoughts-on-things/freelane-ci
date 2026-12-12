package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const serviceStarts = "it starts whenever you log in (loginctl enable-linger keeps it running when you're logged out)"

var logHint = "journalctl --user -u " + serviceName

func unitPath() (string, error) {
	base, err := os.UserConfigDir()
	return filepath.Join(base, "systemd", "user", serviceName+".service"), err
}

func installService(dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path, err := unitPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(systemdUnit(exe, serviceArgs(dir, ""))), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", serviceName}, {"restart", serviceName}} {
		if out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl --user %v: %w: %s", args, err, out)
		}
	}
	return nil
}

func uninstallService() error {
	path, err := unitPath()
	if err != nil {
		return err
	}
	_ = exec.Command("systemctl", "--user", "disable", "--now", serviceName).Run()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	return nil
}

func runAsService(ctx context.Context, serve func(context.Context) error) error { return serve(ctx) }
