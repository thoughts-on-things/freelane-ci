package presence

import (
	"context"
	"os"
	"os/exec"
	"strconv"
)

// Read reports the Mac's power source and idle time.
func Read(ctx context.Context) State {
	var s State
	if out, err := exec.CommandContext(ctx, "pmset", "-g", "batt").Output(); err == nil {
		s.OnBattery = parsePmset(string(out))
	}
	if out, err := exec.CommandContext(ctx, "ioreg", "-c", "IOHIDSystem", "-d", "4").Output(); err == nil {
		s.Idle, s.IdleKnown = parseIoreg(string(out))
	}
	return s
}

// KeepAwake stops idle sleep until release is called, or the agent dies.
func KeepAwake() (release func(), err error) {
	cmd := exec.Command("caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }, nil
}
