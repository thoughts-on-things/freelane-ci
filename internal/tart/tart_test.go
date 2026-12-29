package tart

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/engine"
)

// fakeTart keeps VMs in memory and records each command.
type fakeTart struct {
	mu      sync.Mutex
	vms     map[string]bool // name: running
	calls   []string
	stdin   string
	noGuest bool
	// during runs on each command, to act while a start is under way.
	during func(args []string)
}

func newFake() *fakeTart { return &fakeTart{vms: map[string]bool{}} }

func (f *fakeTart) Run(_ context.Context, stdin io.Reader, stdout io.Writer, args ...string) error {
	f.mu.Lock()
	f.calls = append(f.calls, strings.Join(args, " "))
	during := f.during
	f.mu.Unlock()
	if during != nil {
		during(args)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch args[0] {
	case "list":
		type entry struct {
			Name    string
			State   string
			Running bool
		}
		var list []entry
		for _, name := range slicesSorted(f.vms) {
			list = append(list, entry{name, map[bool]string{true: "running", false: "stopped"}[f.vms[name]], f.vms[name]})
		}
		return json.NewEncoder(stdout).Encode(list)
	case "clone":
		f.vms[args[2]] = false
	case "stop":
		f.vms[args[1]] = false
	case "delete":
		if _, ok := f.vms[args[1]]; !ok {
			return errors.New("does not exist")
		}
		delete(f.vms, args[1])
	case "exec":
		if f.noGuest {
			return errors.New("guest agent not reachable")
		}
		if args[1] == "-i" {
			data, _ := io.ReadAll(stdin)
			f.stdin = string(data)
		}
		if slices.Contains(args, "sw_vers") {
			_, _ = io.WriteString(stdout, "26.1\n")
		}
	}
	return nil
}

// Spawn opens the log as the real CLI does, so a missing directory fails.
func (f *fakeTart) Spawn(log string, args ...string) error {
	file, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_ = file.Close()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "spawn "+strings.Join(args, " "))
	f.vms[args[1]] = true
	return nil
}

func slicesSorted(m map[string]bool) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func newEngine(t *testing.T, f *fakeTart) (*Engine, Config) {
	t.Helper()
	cfg := Config{Image: "ghcr.io/cirruslabs/macos-tahoe-xcode:26.1", CPUs: 4, MemoryMB: 8192,
		Kit: "/kits/actions-runner-osx-arm64.tar.gz", Work: filepath.Join(t.TempDir(), "jobs"), Boot: 50 * time.Millisecond}
	e := New(f, cfg)
	e.poll = time.Millisecond
	return e, cfg
}

var job = engine.Runner{Name: "octocat-macos26-arm64-abcd2345", JITConfig: "secret-jit", OS: "macos", Owner: "octocat"}

func TestStart(t *testing.T) {
	f := newFake()
	e, cfg := newEngine(t, f)
	if err := e.Start(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	vm := "freelane-" + job.Name
	work := filepath.Join(cfg.Work, job.Name)
	want := []string{
		"clone " + cfg.Image + " " + vm,
		"set " + vm + " --cpu 4 --memory 8192",
		"spawn run " + vm + " --no-graphics --no-audio --no-clipboard --dir kit:" + filepath.Dir(cfg.Kit) + ":ro --dir job:" + work + ":ro",
		"exec " + vm + " true",
		"exec -i " + vm + " /bin/bash /Volumes/My Shared Files/job/start.sh",
	}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(f.calls, "\n"), strings.Join(want, "\n"))
	}
	if f.stdin != "secret-jit\n" {
		t.Fatalf("stdin = %q, want the JIT config", f.stdin)
	}
	hook, _ := os.ReadFile(filepath.Join(work, "owner-check.sh"))
	script, _ := os.ReadFile(filepath.Join(work, "start.sh"))
	if !strings.Contains(string(hook), "owner='octocat'") || !strings.Contains(string(script), `"$shared/kit/actions-runner-osx-arm64.tar.gz"`) ||
		!strings.Contains(string(script), `export ACTIONS_RUNNER_HOOK_JOB_STARTED="$HOME/freelane/owner-check.sh"`) || strings.Contains(string(script), "secret") {
		t.Fatalf("hook:\n%s\nstart.sh:\n%s", hook, script)
	}
}

func TestStartRefuses(t *testing.T) {
	e, _ := newEngine(t, newFake())
	for name, r := range map[string]engine.Runner{
		"no owner":  {Name: job.Name, OS: "macos"},
		"bad name":  {Name: "../etc", Owner: "octocat"},
		"bad owner": {Name: job.Name, Owner: "o'brien"},
	} {
		if err := e.Start(t.Context(), r); err == nil {
			t.Errorf("%s: started", name)
		}
	}
}

func TestStartCleansUpAVMThatNeverAnswers(t *testing.T) {
	f := newFake()
	f.noGuest = true
	e, cfg := newEngine(t, f)
	err := e.Start(t.Context(), job)
	if err == nil || !strings.Contains(err.Error(), "guest agent") {
		t.Fatalf("err = %v", err)
	}
	if len(f.vms) != 0 {
		t.Fatalf("VMs left: %v", f.vms)
	}
	if _, err := os.Stat(filepath.Join(cfg.Work, job.Name)); !os.IsNotExist(err) {
		t.Fatalf("work dir left: %v", err)
	}
}

func TestListDeletesFinishedVMs(t *testing.T) {
	f := newFake()
	f.vms = map[string]bool{
		"freelane-mine-running-abcd2345": true,
		"freelane-mine-done-abcd2345":    false,
		"someone-elses-vm":               false,
		"freelane-probe":                 true,
	}
	e, _ := newEngine(t, f)
	got, err := e.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []engine.Container{{Name: "mine-running-abcd2345"}}) {
		t.Fatalf("list = %v", got)
	}
	if _, ok := f.vms["freelane-mine-done-abcd2345"]; ok {
		t.Fatal("finished VM kept")
	}
	if _, ok := f.vms["someone-elses-vm"]; !ok {
		t.Fatal("deleted a VM that isn't ours")
	}
}

// A VM is stopped between its clone and its boot; a report then must not
// take it for finished.
func TestListKeepsVMsBeingStarted(t *testing.T) {
	f := newFake()
	e, _ := newEngine(t, f)
	var listed []engine.Container
	f.during = func(args []string) {
		if args[0] == "set" {
			f.during = nil
			listed, _ = e.List(t.Context())
		}
	}
	if err := e.Start(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(listed, []engine.Container{{Name: job.Name}}) {
		t.Fatalf("listed mid-start: %v", listed)
	}
}

func TestRemove(t *testing.T) {
	f := newFake()
	f.vms = map[string]bool{"freelane-" + job.Name: true}
	e, _ := newEngine(t, f)
	if err := e.Remove(t.Context(), job.Name); err != nil || len(f.vms) != 0 {
		t.Fatalf("remove: %v, VMs %v", err, f.vms)
	}
	if err := e.Remove(t.Context(), job.Name); err != nil {
		t.Fatalf("removing a gone VM: %v", err)
	}
	if !slices.Contains(f.calls, "stop freelane-"+job.Name+" --timeout 0") {
		t.Fatalf("calls = %v, want the running VM stopped", f.calls)
	}
}

func TestProbe(t *testing.T) {
	f := newFake()
	e, _ := newEngine(t, f)
	version, err := e.Probe(t.Context())
	if err != nil || version != "26" {
		t.Fatalf("probe = %q, %v", version, err)
	}
	if len(f.vms) != 0 {
		t.Fatalf("probe left %v", f.vms)
	}
}
