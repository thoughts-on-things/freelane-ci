// Package tart runs each workstation job in a fresh macOS VM with Tart
// (https://tart.run): it clones a VM from an image, shares the runner in,
// starts one job, and deletes the VM once the guest shuts down after it.
package tart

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

// Commands runs the tart CLI.
type Commands interface {
	// Run runs tart with args and waits; its error carries tart's message.
	Run(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) error
	// Spawn starts tart with args in the background, in a session of its own
	// so it outlives the agent, and logs its output to log.
	Spawn(log string, args ...string) error
}

// Config sets up an Engine.
type Config struct {
	// Image is the VM image jobs clone, such as
	// ghcr.io/cirruslabs/macos-tahoe-xcode:26.1.
	Image string
	// CPUs and MemoryMB size each VM. Zero keeps the image's.
	CPUs, MemoryMB int
	// Kit is the runner package, shared read-only into every VM.
	Kit string
	// Work holds a directory per job with what the guest needs to start.
	Work string
	// Boot bounds how long a VM may take to answer. Defaults to 3 minutes.
	Boot time.Duration
}

// Engine runs runners as Tart VMs.
type Engine struct {
	cmd  Commands
	cfg  Config
	poll time.Duration

	mu sync.Mutex
	// starting holds VMs being set up, which List must not take for finished.
	starting map[string]bool
}

// New returns an Engine.
func New(cmd Commands, cfg Config) *Engine {
	if cfg.Boot == 0 {
		cfg.Boot = 3 * time.Minute
	}
	return &Engine{cmd: cmd, cfg: cfg, poll: 2 * time.Second, starting: map[string]bool{}}
}

//go:embed start.sh
var files embed.FS

var startScript = template.Must(template.ParseFS(files, "start.sh"))

// Start clones a VM, boots it and starts the runner's job in it.
func (e *Engine) Start(ctx context.Context, r engine.Runner) (err error) {
	if !protocol.RunnerName.MatchString(r.Name) {
		return fmt.Errorf("refusing to start %q: not a runner name", r.Name)
	}
	// Workstation VMs only ever run their owner's jobs.
	hook, body, err := guard.Hook("macos", r.Owner)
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
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer cancel()
			err = errors.Join(fmt.Errorf("starting VM %s: %w", vm, err), e.Remove(cleanup, r.Name))
		}
	}()

	var script bytes.Buffer
	if err := startScript.Execute(&script, map[string]string{
		"Package": filepath.Base(e.cfg.Kit), "Hook": hook, "HookVariable": guard.HookVariable,
	}); err != nil {
		return err
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	if err := errors.Join(
		os.WriteFile(filepath.Join(work, hook), body, 0o644),
		os.WriteFile(filepath.Join(work, "start.sh"), script.Bytes(), 0o644),
	); err != nil {
		return fmt.Errorf("writing the job's files: %w", err)
	}

	if err := e.tart(ctx, nil, "clone", e.cfg.Image, vm); err != nil {
		return err
	}
	if e.cfg.CPUs > 0 || e.cfg.MemoryMB > 0 {
		args := []string{"set", vm}
		if e.cfg.CPUs > 0 {
			args = append(args, "--cpu", fmt.Sprint(e.cfg.CPUs))
		}
		if e.cfg.MemoryMB > 0 {
			args = append(args, "--memory", fmt.Sprint(e.cfg.MemoryMB))
		}
		if err := e.tart(ctx, nil, args...); err != nil {
			return err
		}
	}
	if err := e.cmd.Spawn(filepath.Join(work, "tart.log"), "run", vm, "--no-graphics", "--no-audio", "--no-clipboard",
		"--dir", "kit:"+filepath.Dir(e.cfg.Kit)+":ro", "--dir", "job:"+work+":ro"); err != nil {
		return fmt.Errorf("running VM: %w", err)
	}
	if err := e.waitForGuest(ctx, vm); err != nil {
		return err
	}
	// The config goes on stdin, so it never shows in the host's process list.
	return e.tart(ctx, strings.NewReader(r.JITConfig+"\n"), "exec", "-i", vm, "/bin/bash", "/Volumes/My Shared Files/job/start.sh")
}

// waitForGuest waits until the VM's guest agent answers.
func (e *Engine) waitForGuest(ctx context.Context, vm string) error {
	ctx, cancel := context.WithTimeout(ctx, e.cfg.Boot)
	defer cancel()
	for {
		err := e.tart(ctx, nil, "exec", vm, "true")
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the VM didn't answer within %s; the image needs the Tart guest agent, which Cirrus Labs images have (last error: %w)", e.cfg.Boot, err)
		case <-time.After(e.poll):
		}
	}
}

// Remove stops and deletes the runner's VM, if it exists.
func (e *Engine) Remove(ctx context.Context, name string) error {
	if !protocol.RunnerName.MatchString(name) {
		return fmt.Errorf("refusing to remove %q: not a runner name", name)
	}
	vms, err := e.vms(ctx)
	if err != nil {
		return err
	}
	for _, vm := range vms {
		if vm.Name == prefix+name {
			return e.delete(ctx, vm)
		}
	}
	return os.RemoveAll(filepath.Join(e.cfg.Work, name))
}

// List returns the running VMs and those starting, and deletes the VMs whose
// job ended and shut them down.
func (e *Engine) List(ctx context.Context) ([]engine.Container, error) {
	vms, err := e.vms(ctx)
	if err != nil {
		return nil, err
	}
	var out []engine.Container
	var errs []error
	for _, vm := range vms {
		e.mu.Lock()
		starting := e.starting[vm.Name]
		e.mu.Unlock()
		if vm.Running || starting {
			out = append(out, engine.Container{Name: strings.TrimPrefix(vm.Name, prefix)})
			continue
		}
		errs = append(errs, e.delete(ctx, vm))
	}
	// A VM that couldn't be deleted shows up again next time; it holds no job.
	return out, errors.Join(errs...)
}

type vm struct {
	Name    string
	Running bool
}

// vms returns this engine's VMs.
func (e *Engine) vms(ctx context.Context) ([]vm, error) {
	var out bytes.Buffer
	if err := e.cmd.Run(ctx, nil, &out, "list", "--source", "local", "--format", "json"); err != nil {
		return nil, fmt.Errorf("listing VMs: %w", err)
	}
	var all []vm
	if err := json.Unmarshal(out.Bytes(), &all); err != nil {
		return nil, fmt.Errorf("reading tart list: %w", err)
	}
	var ours []vm
	for _, v := range all {
		if name, ok := strings.CutPrefix(v.Name, prefix); ok && protocol.RunnerName.MatchString(name) {
			ours = append(ours, v)
		}
	}
	return ours, nil
}

func (e *Engine) delete(ctx context.Context, v vm) error {
	if v.Running {
		if err := e.tart(ctx, nil, "stop", v.Name, "--timeout", "0"); err != nil {
			return err
		}
	}
	return errors.Join(e.tart(ctx, nil, "delete", v.Name), os.RemoveAll(filepath.Join(e.cfg.Work, strings.TrimPrefix(v.Name, prefix))))
}

func (e *Engine) tart(ctx context.Context, stdin io.Reader, args ...string) error {
	if err := e.cmd.Run(ctx, stdin, io.Discard, args...); err != nil {
		return fmt.Errorf("tart %s: %w", args[0], err)
	}
	return nil
}

// probeVM is the VM Probe boots; outside the runner name pattern, so List
// leaves it alone even in another agent process.
const probeVM = prefix + "probe"

// Probe boots the image once, checks the runner can start in it, and returns
// the macOS major version it runs, such as "26": the version jobs pin.
func (e *Engine) Probe(ctx context.Context) (version string, err error) {
	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = e.cmd.Run(ctx, nil, io.Discard, "stop", probeVM, "--timeout", "0")
		_ = e.cmd.Run(ctx, nil, io.Discard, "delete", probeVM)
	}
	cleanup() // left over from an interrupted probe
	defer cleanup()
	if err := os.MkdirAll(e.cfg.Work, 0o700); err != nil {
		return "", err
	}
	if err := e.tart(ctx, nil, "clone", e.cfg.Image, probeVM); err != nil {
		return "", err
	}
	if err := e.cmd.Spawn(filepath.Join(e.cfg.Work, "probe.log"), "run", probeVM, "--no-graphics", "--no-audio", "--no-clipboard"); err != nil {
		return "", fmt.Errorf("running VM: %w", err)
	}
	if err := e.waitForGuest(ctx, probeVM); err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := e.cmd.Run(ctx, nil, &out, "exec", probeVM, "sw_vers", "-productVersion"); err != nil {
		return "", fmt.Errorf("reading the guest's macOS version: %w", err)
	}
	major, _, _ := strings.Cut(strings.TrimSpace(out.String()), ".")
	if major == "" || strings.Trim(major, "0123456789") != "" {
		return "", fmt.Errorf("the guest reported macOS version %q", out.String())
	}
	return major, nil
}
