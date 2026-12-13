package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/agent"
	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/docker"
	"github.com/thoughts-on-things/freelane-ci/internal/engine"
	"github.com/thoughts-on-things/freelane-ci/internal/hyperv"
	"github.com/thoughts-on-things/freelane-ci/internal/presence"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
	"github.com/thoughts-on-things/freelane-ci/internal/runnerkit"
	"github.com/thoughts-on-things/freelane-ci/internal/tart"
)

// configFile holds a workstation's settings, next to its identity.
const configFile = "workstation.json"

// workstation is what `up` sets up and `run` serves.
type workstation struct {
	Server string `json:"server"`
	Owner  string `json:"owner"`
	// RunOnBattery, RunWhileInUse and IdleMinutes are the owner's policy.
	RunOnBattery  bool `json:"run_on_battery"`
	RunWhileInUse bool `json:"run_while_in_use"`
	IdleMinutes   int  `json:"idle_minutes"`

	Linux   *linuxGuests   `json:"linux,omitempty"`
	MacOS   *macGuests     `json:"macos,omitempty"`
	Windows *windowsGuests `json:"windows,omitempty"`
}

// linuxGuests run in containers.
type linuxGuests struct {
	DockerHost string `json:"docker_host"`
	Slots      int    `json:"slots"`
}

// macGuests run in Tart VMs.
type macGuests struct {
	Tart     string `json:"tart"`
	Image    string `json:"image"`
	Version  string `json:"version"`
	Slots    int    `json:"slots"`
	CPUs     int    `json:"cpus,omitempty"`
	MemoryMB int    `json:"memory_mb,omitempty"`
}

// windowsGuests run in Hyper-V VMs over an imported image.
type windowsGuests struct {
	Version  string `json:"version"`
	User     string `json:"user"`
	Password string `json:"password"`
	Switch   string `json:"switch"`
	Slots    int    `json:"slots"`
	CPUs     int    `json:"cpus"`
	MemoryMB int    `json:"memory_mb"`
}

func newWorkstation(server string) workstation {
	return workstation{Server: server, RunWhileInUse: presence.DefaultPolicy.RunWhileInUse, IdleMinutes: int(presence.DefaultPolicy.IdleFor / time.Minute)}
}

func (w workstation) policy() presence.Policy {
	return presence.Policy{RunOnBattery: w.RunOnBattery, RunWhileInUse: w.RunWhileInUse, IdleFor: time.Duration(w.IdleMinutes) * time.Minute}
}

// platforms is what the workstation offers the control plane.
func (w workstation) platforms() []*freelanev1.Platform {
	var out []*freelanev1.Platform
	if w.Linux != nil {
		out = append(out, &freelanev1.Platform{Os: "linux", Slots: int32(w.Linux.Slots)})
	}
	if w.MacOS != nil && w.MacOS.Version != "" {
		out = append(out, &freelanev1.Platform{Os: "macos", OsVersion: w.MacOS.Version, Slots: int32(w.MacOS.Slots)})
	}
	if w.Windows != nil {
		out = append(out, &freelanev1.Platform{Os: "windows", OsVersion: w.Windows.Version, Slots: int32(w.Windows.Slots)})
	}
	return out
}

func (w workstation) slots() int {
	total := 0
	for _, p := range w.platforms() {
		total += int(p.Slots)
	}
	return total
}

// dataDir is where a workstation keeps its identity, settings, runner
// package and job files: the user's own, never shared with other accounts.
func dataDir() (string, error) {
	if dir := os.Getenv("FREELANE_AGENT_DIR"); dir != "" {
		return dir, nil
	}
	if runtime.GOOS == "windows" {
		// The agent runs as a service, so its settings, credential and VM disks
		// live where the service and administrators reach them, not in a profile.
		base := os.Getenv("ProgramData")
		if base == "" {
			return "", errors.New("%ProgramData% isn't set")
		}
		return filepath.Join(base, "Freelane"), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Freelane"), nil
}

// loadWorkstation reads the settings in dir, or fs.ErrNotExist.
func loadWorkstation(dir string) (workstation, error) {
	data, err := os.ReadFile(filepath.Join(dir, configFile))
	if err != nil {
		return workstation{}, err
	}
	var w workstation
	if err := json.Unmarshal(data, &w); err != nil {
		return workstation{}, fmt.Errorf("%s is damaged: %w", filepath.Join(dir, configFile), err)
	}
	return w, nil
}

// save writes the settings, readable only by their owner: they hold the
// Windows guest account's password.
func (w workstation) save(dir string) error {
	data, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return err
	}
	return agent.WriteFile(filepath.Join(dir, configFile), append(data, '\n'))
}

// connected loads a workstation's settings and identity, with a hint when
// the machine was never set up.
func connected(dir string) (workstation, agent.Identity, error) {
	w, err := loadWorkstation(dir)
	if err == nil {
		var id agent.Identity
		id, err = agent.LoadIdentity(dir)
		if err == nil {
			return w, id, nil
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = errors.New("this computer isn't a workstation yet; run freelane-agent up <your Freelane URL>")
	}
	return workstation{}, agent.Identity{}, err
}

// engines builds a runner engine for each guest the workstation runs.
func (w workstation) engines(ctx context.Context, dir, agentID string, client *http.Client) (engine.ByOS, error) {
	return w.guests(dir, agentID, func(platform string) (string, error) {
		return runnerkit.Fetch(ctx, client, runnerkit.DefaultSource, filepath.Join(dir, "runner"), platform)
	})
}

// guests returns an engine for each guest the workstation runs, with the
// runner kit that kit returns for a VM platform.
func (w workstation) guests(dir, agentID string, kit func(platform string) (string, error)) (engine.ByOS, error) {
	engines := engine.ByOS{}
	if w.Linux != nil {
		dockerClient, err := docker.Client(w.Linux.DockerHost)
		if err != nil {
			return nil, err
		}
		engines["linux"] = docker.New(dockerClient, "http://docker", docker.Config{Agent: agentID})
	}
	jobs := filepath.Join(dir, "jobs")
	if w.MacOS != nil && w.MacOS.Version != "" {
		kit, err := kit("darwin/arm64")
		if err != nil {
			return nil, err
		}
		engines["macos"] = tart.New(tart.CLI{Path: w.MacOS.Tart}, tart.Config{
			Image: w.MacOS.Image, CPUs: w.MacOS.CPUs, MemoryMB: w.MacOS.MemoryMB, Kit: kit, Work: jobs,
		})
	}
	if w.Windows != nil {
		kit, err := kit("windows/" + runtime.GOARCH)
		if err != nil {
			return nil, err
		}
		engines["windows"] = hyperv.New(hyperv.WindowsPowerShell{}, w.Windows.config(dir, kit))
	}
	return engines, nil
}

// removeGuests removes every runner the workstation's guests still hold, so
// none outlives the agent. Removing needs no runner kit.
func (w workstation) removeGuests(ctx context.Context, dir, agentID string) error {
	engines, err := w.guests(dir, agentID, func(string) (string, error) { return "", nil })
	if err != nil {
		return err
	}
	runners, err := engines.List(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range runners {
		errs = append(errs, engines.Remove(ctx, r.Name))
	}
	return errors.Join(errs...)
}

// baseImage is where `image import` keeps the Windows guest image.
func baseImage(dir string) string { return filepath.Join(dir, "images", "windows.vhdx") }

func (g windowsGuests) config(dir, kit string) hyperv.Config {
	return hyperv.Config{
		Base: baseImage(dir), User: g.User, Password: g.Password, CPUs: g.CPUs, MemoryMB: g.MemoryMB,
		Switch: g.Switch, Kit: kit, Work: filepath.Join(dir, "jobs"),
	}
}

// serveWorkstation runs the workstation's jobs until ctx ends.
func serveWorkstation(ctx context.Context, dir string, logger *slog.Logger) error {
	w, id, err := connected(dir)
	if err != nil {
		return err
	}
	if len(w.platforms()) == 0 {
		return errors.New("this workstation runs no guests; run freelane-agent up to set some up")
	}
	// Without its owner it can't refuse anyone else's jobs, so it runs none.
	if !protocol.Login.MatchString(w.Owner) {
		return fmt.Errorf("%s names no owner; run freelane-agent uninstall, then up", filepath.Join(dir, configFile))
	}
	client := &http.Client{}
	engines, err := w.engines(ctx, dir, id.AgentID, client)
	if err != nil {
		return err
	}
	logger = logger.With("agent", id.Name)
	policy := w.policy()
	awake := &keepAwake{logger: logger}
	defer awake.set(false)
	a := agent.New(agent.Config{
		Client: agent.NewClient(client, w.Server, id.Credential),
		Engine: engines,
		Offer:  &freelanev1.ConnectRequest{Arch: runtime.GOARCH, Slots: int32(w.slots()), Platforms: w.platforms(), Version: version()},
		Away:   func(ctx context.Context) freelanev1.Away { return awayCodes[policy.Reason(presence.Read(ctx))] },
		Busy:   awake.set,
		Owner:  w.Owner,
		Logger: logger,
	})
	logger.Info("freelane-agent starting as a workstation", "server", w.Server, "owner", w.Owner, "platforms", w.platforms())
	if err := a.Run(ctx); err != nil {
		return fmt.Errorf("%w (if it was removed on Machines, run freelane-agent up again)", err)
	}
	return nil
}

var awayCodes = map[string]freelanev1.Away{
	"":           freelanev1.Away_AWAY_UNSPECIFIED,
	"on_battery": freelanev1.Away_AWAY_ON_BATTERY,
	"in_use":     freelanev1.Away_AWAY_IN_USE,
}

// keepAwake holds off sleep while the workstation has jobs.
type keepAwake struct {
	logger  *slog.Logger
	mu      sync.Mutex
	release func()
}

func (k *keepAwake) set(busy bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case busy && k.release == nil:
		release, err := presence.KeepAwake()
		if err != nil {
			k.logger.Warn("could not keep the computer awake for its jobs", "error", err)
			return
		}
		k.release = release
	case !busy && k.release != nil:
		k.release()
		k.release = nil
	}
}
