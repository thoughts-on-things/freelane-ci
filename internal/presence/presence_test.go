package presence

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReason(t *testing.T) {
	strict := Policy{IdleFor: 10 * time.Minute}
	cases := []struct {
		name   string
		policy Policy
		state  State
		want   string
	}{
		{"default, plugged in and busy", DefaultPolicy, State{Idle: time.Second, IdleKnown: true}, ""},
		{"default, on battery", DefaultPolicy, State{OnBattery: true}, "on_battery"},
		{"battery allowed", Policy{RunOnBattery: true, RunWhileInUse: true}, State{OnBattery: true}, ""},
		{"in use", strict, State{Idle: time.Minute, IdleKnown: true}, "in_use"},
		{"idle long enough", strict, State{Idle: 11 * time.Minute, IdleKnown: true}, ""},
		{"idle unknown", strict, State{}, ""},
	}
	for _, c := range cases {
		if got := c.policy.Reason(c.state); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestParsePmset(t *testing.T) {
	if !parsePmset("Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1)\t80%; discharging") {
		t.Error("battery not seen")
	}
	if parsePmset("Now drawing from 'AC Power'\n -InternalBattery-0 (id=1)\t100%; charged") || parsePmset("") {
		t.Error("AC taken for battery")
	}
}

func TestParseIoreg(t *testing.T) {
	idle, ok := parseIoreg(`    | |   "HIDIdleTime" = 61500000000` + "\n")
	if !ok || idle != 61500*time.Millisecond {
		t.Fatalf("idle = %v, %v", idle, ok)
	}
	if _, ok := parseIoreg("nothing"); ok {
		t.Fatal("idle read from nothing")
	}
}

func TestLinuxOnBattery(t *testing.T) {
	supply := func(root, name, kind, online string) {
		dir := filepath.Join(root, name)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "type"), []byte(kind+"\n"), 0o644)
		if online != "" {
			_ = os.WriteFile(filepath.Join(dir, "online"), []byte(online+"\n"), 0o644)
		}
	}
	laptop := t.TempDir()
	supply(laptop, "AC", "Mains", "0")
	supply(laptop, "BAT0", "Battery", "")
	if !linuxOnBattery(laptop) {
		t.Error("unplugged laptop not on battery")
	}
	supply(laptop, "AC", "Mains", "1")
	if linuxOnBattery(laptop) {
		t.Error("plugged-in laptop on battery")
	}
	if linuxOnBattery(t.TempDir()) {
		t.Error("desktop without supplies on battery")
	}
}
