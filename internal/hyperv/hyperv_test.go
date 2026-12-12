package hyperv

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/thoughts-on-things/freelane-ci/internal/engine"
)

// fakePS answers scripts by what they do and records them.
type fakePS struct {
	mu      sync.Mutex
	scripts []string
	vms     map[string]string // name: state
	fail    string
	during  func(script string)
}

func (f *fakePS) Run(_ context.Context, script string, stdout io.Writer) error {
	f.mu.Lock()
	f.scripts = append(f.scripts, script)
	during := f.during
	f.mu.Unlock()
	if during != nil {
		during(script)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != "" && strings.Contains(script, f.fail) {
		return &exec.ExitError{}
	}
	switch {
	case strings.HasPrefix(script, "ConvertTo-Json"):
		var list []map[string]string
		for _, name := range sortedKeys(f.vms) {
			list = append(list, map[string]string{"Name": name, "State": f.vms[name]})
		}
		if list == nil {
			list = []map[string]string{}
		}
		return json.NewEncoder(stdout).Encode(list)
	case strings.Contains(script, "Remove-VM"):
		for name := range f.vms {
			if strings.Contains(script, "'"+name+"'") {
				delete(f.vms, name)
			}
		}
	case strings.Contains(script, "Win32_OperatingSystem"):
		_, _ = io.WriteString(stdout, "Microsoft Windows Server 2025 Datacenter\r\n")
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func newEngine(t *testing.T, ps PowerShell) (*Engine, Config) {
	cfg := Config{Base: `C:\images\o'base.vhdx`, User: "runner", Password: "pa'ss", CPUs: 4, MemoryMB: 8192,
		Switch: "Default Switch", Kit: `C:\kits\actions-runner-win-x64.zip`, Work: t.TempDir()}
	return New(ps, cfg), cfg
}

var job = engine.Runner{Name: "octocat-windows2025-x64-abcd2345", JITConfig: "secret-jit", OS: "windows", Owner: "octocat"}

func TestStart(t *testing.T) {
	ps := &fakePS{vms: map[string]string{}}
	e, cfg := newEngine(t, ps)
	if err := e.Start(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if len(ps.scripts) != 1 {
		t.Fatalf("ran %d scripts", len(ps.scripts))
	}
	s := ps.scripts[0]
	work := filepath.Join(cfg.Work, job.Name)
	for _, want := range []string{
		"$name = 'freelane-" + job.Name + "'",
		"-ParentPath 'C:\\images\\o''base.vhdx' -Differencing",
		"-ProcessorCount 4",
		"(8192 * 1MB)",
		"ConvertTo-SecureString 'pa''ss'",
		"-ArgumentList 'secret-jit', 'runner', 'pa''ss'",
		"-Path (Join-Path '" + work + "' 'owner-check.ps1') -Destination C:\\freelane\\owner-check.ps1",
		"within 300s",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("start script lacks %q:\n%s", want, s)
		}
	}
	hook, _ := os.ReadFile(filepath.Join(work, "owner-check.ps1"))
	jobScript, _ := os.ReadFile(filepath.Join(work, "job.ps1"))
	if !strings.Contains(string(hook), "$owner = 'octocat'") || !strings.Contains(string(jobScript), `$env:ACTIONS_RUNNER_HOOK_JOB_STARTED = 'C:\freelane\owner-check.ps1'`) ||
		strings.Contains(string(jobScript), "secret") {
		t.Fatalf("hook:\n%s\njob.ps1:\n%s", hook, jobScript)
	}
}

func TestStartRefusesWithoutAnOwner(t *testing.T) {
	ps := &fakePS{vms: map[string]string{}}
	e, _ := newEngine(t, ps)
	if err := e.Start(t.Context(), engine.Runner{Name: job.Name, OS: "windows"}); err == nil || len(ps.scripts) != 0 {
		t.Fatalf("started without an owner: %v, %v", err, ps.scripts)
	}
}

func TestStartCleansUpAfterAFailure(t *testing.T) {
	ps := &fakePS{vms: map[string]string{}, fail: "New-VHD"}
	e, cfg := newEngine(t, ps)
	if err := e.Start(t.Context(), job); err == nil {
		t.Fatal("started")
	}
	if last := ps.scripts[len(ps.scripts)-1]; !strings.Contains(last, "Remove-VM") {
		t.Fatalf("last script:\n%s\nwant the VM removed", last)
	}
	if _, err := os.Stat(filepath.Join(cfg.Work, job.Name)); !os.IsNotExist(err) {
		t.Fatalf("work dir left: %v", err)
	}
}

func TestList(t *testing.T) {
	ps := &fakePS{vms: map[string]string{
		"freelane-a-running-abcd2345": "Running",
		"freelane-a-done-abcd2345":    "Off",
		"freelane-probe":              "Running",
		"freelane-hand-made":          "Off",
	}}
	e, _ := newEngine(t, ps)
	got, err := e.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []engine.Container{{Name: "a-running-abcd2345"}}) {
		t.Fatalf("list = %v", got)
	}
	if _, ok := ps.vms["freelane-a-done-abcd2345"]; ok {
		t.Fatal("finished VM kept")
	}
	if _, ok := ps.vms["freelane-hand-made"]; !ok {
		t.Fatal("deleted a VM that isn't a runner")
	}
	ps.vms = map[string]string{}
	if got, err := e.List(t.Context()); err != nil || len(got) != 0 {
		t.Fatalf("empty list = %v, %v", got, err)
	}
}

func TestListKeepsVMsBeingStarted(t *testing.T) {
	ps := &fakePS{vms: map[string]string{}}
	e, _ := newEngine(t, ps)
	var listed []engine.Container
	ps.during = func(script string) {
		if strings.Contains(script, "New-VHD") {
			ps.during = nil
			ps.vms["freelane-"+job.Name] = "Off"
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

func TestProbe(t *testing.T) {
	ps := &fakePS{vms: map[string]string{}}
	e, _ := newEngine(t, ps)
	if v, err := e.Probe(t.Context()); err != nil || v != "2025" {
		t.Fatalf("probe = %q, %v", v, err)
	}
}

func TestVersion(t *testing.T) {
	for caption, want := range map[string]string{
		"Microsoft Windows Server 2025 Datacenter": "2025",
		"Microsoft Windows Server 2022 Standard":   "2022",
		"Microsoft Windows 11 Pro":                 "11",
		"Microsoft Windows 11 Enterprise":          "11",
		"Something else":                           "",
	} {
		got, err := Version(caption)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("Version(%q) = %q, %v; want %q", caption, got, err, want)
		}
	}
}

// The rendered scripts must parse as PowerShell; a typo would only show on a
// real Windows machine otherwise.
func TestScriptsParse(t *testing.T) {
	if _, err := exec.LookPath("pwsh"); err != nil {
		t.Skip("no pwsh")
	}
	ps := &fakePS{vms: map[string]string{}}
	e, _ := newEngine(t, ps)
	if err := e.Start(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.List(t.Context()); err != nil {
		t.Fatal(err)
	}
	jobScript, _ := os.ReadFile(filepath.Join(e.cfg.Work, job.Name, "job.ps1"))
	for _, script := range append(ps.scripts, string(jobScript)) {
		check := exec.Command("pwsh", "-NoProfile", "-NonInteractive", "-Command",
			`$errors = $null; [void][System.Management.Automation.Language.Parser]::ParseInput([Console]::In.ReadToEnd(), [ref]$null, [ref]$errors); if ($errors) { $errors | ForEach-Object { $_.ToString() }; exit 1 }`)
		check.Stdin = strings.NewReader(script)
		if out, err := check.CombinedOutput(); err != nil {
			t.Errorf("script doesn't parse: %s\n%s", out, script)
		}
	}
}
