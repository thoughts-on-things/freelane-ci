// Package engine names what an agent asks of the thing that runs its runners:
// containers on a server, and containers or VMs on a workstation.
package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Runner is a single-job runner to start.
type Runner struct {
	Name string
	Pool string
	// Image is the container image of a Linux runner. VM engines bring their own.
	Image     string
	JITConfig string
	// NanoCPUs and Memory cap the runner. Zero means no limit.
	NanoCPUs int64
	Memory   int64
	// OS is the guest: linux, macos or windows. Empty means linux.
	OS string
	// Owner, when set, is the only GitHub login whose jobs the runner may
	// run: a hook fails every other job before its first step.
	Owner string
}

// Container is a runner that exists on the machine, as a container or a VM.
type Container struct {
	Name string
	Pool string
	// Addr is the runner's IP as the agent sees it, empty until it runs or
	// when the engine can't tell.
	Addr string
}

// Engine runs runners.
type Engine interface {
	Start(context.Context, Runner) error
	// Remove stops and deletes a runner. One that is already gone is done.
	Remove(ctx context.Context, name string) error
	// List returns the runners that exist, and cleans up those that finished.
	List(context.Context) ([]Container, error)
}

// ByOS runs each runner on the engine for its guest OS.
type ByOS map[string]Engine

// Start starts r on the engine for its OS.
func (b ByOS) Start(ctx context.Context, r Runner) error {
	guest := r.OS
	if guest == "" {
		guest = "linux"
	}
	e, ok := b[guest]
	if !ok {
		return fmt.Errorf("refusing to start %s: this machine runs no %s guests", r.Name, guest)
	}
	return e.Start(ctx, r)
}

// Remove asks every engine to remove name; only the one that has it acts.
func (b ByOS) Remove(ctx context.Context, name string) error {
	var errs []error
	for _, guest := range slices.Sorted(maps.Keys(b)) {
		errs = append(errs, b[guest].Remove(ctx, name))
	}
	return errors.Join(errs...)
}

// List returns every engine's runners.
func (b ByOS) List(ctx context.Context) ([]Container, error) {
	var all []Container
	for _, guest := range slices.Sorted(maps.Keys(b)) {
		containers, err := b[guest].List(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing %s runners: %w", guest, err)
		}
		all = append(all, containers...)
	}
	return all, nil
}
