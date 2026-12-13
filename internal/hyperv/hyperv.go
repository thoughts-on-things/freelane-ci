// Package hyperv runs each workstation job in a fresh Windows VM with
// Hyper-V: a differencing disk over the owner's base image, so every job
// starts clean and the base is never written. The agent reaches the guest
// with PowerShell Direct, which needs no network, and deletes the VM once the
// guest shuts down after its job.
package hyperv

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/engine"
	"github.com/thoughts-on-things/freelane-ci/internal/guard"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

// prefix marks the VMs this engine owns, so it never touches anyone else's.
const prefix = "freelane-"

// PowerShell runs scripts in Windows PowerShell.
type PowerShell interface {
	// Run runs script, passed on stdin so its secrets never reach a command
	// line, and writes its output to stdout. Its error carries the script's.
	Run(ctx context.Context, script string, stdout io.Writer) error
}

// Config sets up an Engine.
type Config struct {
	// Base is the guest image: a VHDX that boots Windows with User's account.
	// Jobs only ever read it.
	Base           string
	User, Password string
	// CPUs and MemoryMB size each VM.
	CPUs, MemoryMB int
	// Switch is the virtual switch VMs join for internet access.
	Switch string
	// Kit is the runner package, copied into every VM.
	Kit string
	// Work holds each job's disk and files.
	Work string
	// Boot bounds how long a VM may take to accept the account. Defaults to 5 minutes.
	Boot time.Duration
}

// Engine runs runners as Hyper-V VMs.
type Engine struct {
	ps  PowerShell
	cfg Config

	mu       sync.Mutex
	starting map[string]bool
}

// New returns an Engine.
func New(ps PowerShell, cfg Config) *Engine {
	if cfg.Boot == 0 {
		cfg.Boot = 5 * time.Minute
	}
	return &Engine{ps: ps, cfg: cfg, starting: map[string]bool{}}
}

//go:embed boot.ps1 job.ps1 start.ps1 probe.ps1
var files embed.FS

var scripts = template.Must(template.New("").Funcs(template.FuncMap{"q": quote}).ParseFS(files, "*.ps1"))

// quote makes s a PowerShell string literal.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func (e *Engine) script(name string, data map[string]any) (string, error) {
	data["Config"] = e.cfg
	var out bytes.Buffer
	if err := scripts.ExecuteTemplate(&out, name, data); err != nil {
		return "", fmt.Errorf("writing %s: %w", name, err)
	}
	return out.String(), nil
}

// Start creates a VM over the base image, boots it and starts the job in it.
func (e *Engine) Start(ctx context.Context, r engine.Runner) (err error) {
	if !protocol.RunnerName.MatchString(r.Name) {
		return fmt.Errorf("refusing to start %q: not a runner name", r.Name)
	}
	hook, body, err := guard.Hook("windows", r.Owner)
	if err != nil {
		return fmt.Errorf("refusing to start %s: %w", r.Name, err)
	}
	vm, work := prefix+r.Name, filepath.Join(e.cfg.Work, r.Name)
	e.mu.Lock()
	e.starting[vm] = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.starting, vm)
		e.mu.Unlock()
		if err != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
			defer cancel()
			err = errors.Join(fmt.Errorf("starting VM %s: %w", vm, err), e.Remove(cleanup, r.Name))
		}
	}()

	job, err := e.script("job.ps1", map[string]any{"Hook": hook, "HookVariable": guard.HookVariable})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	if err := errors.Join(
		os.WriteFile(filepath.Join(work, hook), body, 0o644),
		os.WriteFile(filepath.Join(work, "job.ps1"), []byte(job), 0o644),
	); err != nil {
		return fmt.Errorf("writing the job's files: %w", err)
	}
	start, err := e.script("start.ps1", map[string]any{
		"VM": vm, "Disk": filepath.Join(work, "disk.vhdx"), "Work": work, "Hook": hook, "JIT": r.JITConfig,
		"BootSeconds": int(e.cfg.Boot.Seconds()),
	})
	if err != nil {
		return err
	}
	return e.ps.Run(ctx, start, io.Discard)
}

// Remove turns off and deletes the runner's VM and disk, if they exist.
func (e *Engine) Remove(ctx context.Context, name string) error {
	if !protocol.RunnerName.MatchString(name) {
		return fmt.Errorf("refusing to remove %q: not a runner name", name)
	}
	return e.delete(ctx, prefix+name)
}

// List returns the running VMs and those starting, and deletes the VMs whose
// job ended and shut them down.
func (e *Engine) List(ctx context.Context) ([]engine.Container, error) {
	var out bytes.Buffer
	if err := e.ps.Run(ctx, "ConvertTo-Json -Compress -InputObject @(Get-VM -Name "+quote(prefix+"*")+
		" | ForEach-Object { @{ Name = $_.Name; State = [string]$_.State } })", &out); err != nil {
		return nil, fmt.Errorf("listing VMs: %w", err)
	}
	var vms []struct{ Name, State string }
	if err := json.Unmarshal(out.Bytes(), &vms); err != nil {
		return nil, fmt.Errorf("reading Get-VM: %w", err)
	}
	var containers []engine.Container
	var errs []error
	for _, vm := range vms {
		name, ok := strings.CutPrefix(vm.Name, prefix)
		if !ok || !protocol.RunnerName.MatchString(name) {
			continue
		}
		e.mu.Lock()
		starting := e.starting[vm.Name]
		e.mu.Unlock()
		if vm.State != "Off" || starting {
			containers = append(containers, engine.Container{Name: name})
			continue
		}
		errs = append(errs, e.delete(ctx, vm.Name))
	}
	return containers, errors.Join(errs...)
}

func (e *Engine) delete(ctx context.Context, vm string) error {
	work := filepath.Join(e.cfg.Work, strings.TrimPrefix(vm, prefix))
	script := "$ErrorActionPreference = 'Stop'\n" +
		"$vm = Get-VM -Name " + quote(vm) + " -ErrorAction SilentlyContinue\n" +
		"if ($vm) { Stop-VM -VM $vm -TurnOff -Force; Remove-VM -VM $vm -Force }\n"
	if err := e.ps.Run(ctx, script, io.Discard); err != nil {
		return fmt.Errorf("deleting VM %s: %w", vm, err)
	}
	return os.RemoveAll(work)
}

// Probe boots the base image once, checks the account signs in, and returns
// the Windows version jobs pin to reach it, such as "2025" or "11".
func (e *Engine) Probe(ctx context.Context) (string, error) {
	vm, work := prefix+"probe", filepath.Join(e.cfg.Work, "probe")
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		_ = e.delete(cleanup, vm)
	}()
	if err := e.delete(ctx, vm); err != nil { // left over from an interrupted probe
		return "", err
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		return "", err
	}
	probe, err := e.script("probe.ps1", map[string]any{"VM": vm, "Disk": filepath.Join(work, "disk.vhdx"), "BootSeconds": int(e.cfg.Boot.Seconds())})
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := e.ps.Run(ctx, probe, &out); err != nil {
		return "", err
	}
	return Version(out.String())
}

// Version reads the version jobs pin from a Windows product name: the year
// of a Server release, or the number of a desktop one.
func Version(caption string) (string, error) {
	fields := strings.Fields(caption)
	for i, f := range fields {
		if (f == "Server" || f == "Windows") && i+1 < len(fields) && fields[i+1] != "Server" {
			if v := fields[i+1]; v != "" && strings.Trim(v, "0123456789") == "" {
				return v, nil
			}
		}
	}
	return "", fmt.Errorf("can't tell the Windows version from %q", strings.TrimSpace(caption))
}
