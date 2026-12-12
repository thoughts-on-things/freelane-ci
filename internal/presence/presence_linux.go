package presence

import (
	"context"
	"os/exec"
)

// Read reports whether the machine runs on battery. Linux has no one way to
// tell idle time across desktops, so in-use detection is off.
func Read(context.Context) State {
	return State{OnBattery: linuxOnBattery("/sys/class/power_supply")}
}

// KeepAwake holds a systemd sleep inhibitor until release is called, where
// systemd runs.
func KeepAwake() (release func(), err error) {
	path, err := exec.LookPath("systemd-inhibit")
	if err != nil {
		return func() {}, nil
	}
	cmd := exec.Command(path, "--what=sleep:idle", "--who=freelane-agent", "--why=Running a CI job", "sleep", "infinity")
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }, nil
}
