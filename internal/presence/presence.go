// Package presence tells whether a workstation's owner would mind a job now:
// whether it runs on battery, and how long since someone last used it. It
// also keeps the machine awake while jobs run.
package presence

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// State is what the machine reports about itself.
type State struct {
	OnBattery bool
	// Idle is how long since the last keyboard or mouse input, when IdleKnown.
	Idle      time.Duration
	IdleKnown bool
}

// Reason says why the machine should take no new jobs: on_battery, in_use,
// or empty when it may.
func (p Policy) Reason(s State) string {
	switch {
	case s.OnBattery && !p.RunOnBattery:
		return "on_battery"
	case !p.RunWhileInUse && s.IdleKnown && s.Idle < p.IdleFor:
		return "in_use"
	}
	return ""
}

// Policy is the owner's choice of when their machine takes jobs.
type Policy struct {
	RunOnBattery  bool
	RunWhileInUse bool
	// IdleFor is how long without input counts as not in use.
	IdleFor time.Duration
}

// DefaultPolicy runs jobs while someone works, but not on battery.
var DefaultPolicy = Policy{RunWhileInUse: true, IdleFor: 10 * time.Minute}

// pmsetSource is the power source line of `pmset -g batt` on macOS.
var pmsetSource = regexp.MustCompile(`drawing from '([^']+)'`)

// parsePmset reads whether `pmset -g batt` says the Mac runs on battery.
func parsePmset(out string) bool {
	m := pmsetSource.FindStringSubmatch(out)
	return m != nil && m[1] == "Battery Power"
}

var hidIdle = regexp.MustCompile(`"HIDIdleTime" = (\d+)`)

// parseIoreg reads the idle time from `ioreg -c IOHIDSystem -d 4`, in
// nanoseconds there.
func parseIoreg(out string) (time.Duration, bool) {
	m := hidIdle.FindStringSubmatch(out)
	if m == nil {
		return 0, false
	}
	ns, err := strconv.ParseInt(m[1], 10, 64)
	return time.Duration(ns), err == nil
}

// linuxOnBattery reads the power supplies under root (/sys/class/power_supply):
// on battery when the machine has a mains supply and none is online. A
// desktop with no supply listed counts as plugged in.
func linuxOnBattery(root string) bool {
	supplies, _ := filepath.Glob(filepath.Join(root, "*", "type"))
	mains, online := false, false
	for _, typeFile := range supplies {
		if read(typeFile) != "Mains" {
			continue
		}
		mains = true
		if read(filepath.Join(filepath.Dir(typeFile), "online")) == "1" {
			online = true
		}
	}
	return mains && !online
}

func read(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	line, _ := bufio.NewReader(f).ReadString('\n')
	return strings.TrimSpace(line)
}
