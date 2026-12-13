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
// systemd runs. The inhibitor waits on a pipe from the agent, so it ends when
// released or when the agent dies, and leaves nothing behind.
func KeepAwake() (release func(), err error) {
	path, err := exec.LookPath("systemd-inhibit")
	if err != nil {
		return func() {}, nil
	}
	cmd := exec.Command(path, "--what=sleep:idle", "--who=freelane-agent", "--why=Running a CI job", "cat")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() { _ = stdin.Close(); _ = cmd.Wait() }, nil
}
