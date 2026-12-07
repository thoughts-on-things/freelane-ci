// Package autoscaler keeps one ephemeral runner per assigned job for a GitHub
// runner scale set, on whatever Backend runs the runners.
package autoscaler

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/actions/scaleset"
	"github.com/actions/scaleset/listener"
)

// Runner is one ephemeral runner. JITConfig is only set when starting it.
type Runner struct {
	Name      string
	ID        int
	JITConfig string
	// Addr is the IP address the runner's requests come from. List sets it.
	Addr string
}

// Backend runs runners. Docker ships first; Levelrail and VMs come later.
type Backend interface {
	// Start launches a runner that registers with its JIT config, runs one job and exits.
	Start(ctx context.Context, r Runner) error
	// Remove stops and deletes a runner. A runner that is already gone is not an error.
	Remove(ctx context.Context, name string) error
	// List returns this scale set's runners that are still running.
	List(ctx context.Context) ([]Runner, error)
}

// GitHub is the slice of the scale set API the scaler uses.
type GitHub interface {
	AcquireJobs(ctx context.Context, requestIDs []int64) ([]int64, error)
	GenerateJitRunnerConfig(ctx context.Context, setting *scaleset.RunnerScaleSetJitRunnerSetting, scaleSetID int) (*scaleset.RunnerScaleSetJitRunnerConfig, error)
	RemoveRunner(ctx context.Context, runnerID int64) error
}

// Config sizes the pool.
type Config struct {
	ScaleSetID int
	// Name prefixes runner names.
	Name       string
	MinRunners int
	MaxRunners int
	// NewSuffix makes runner names unique. Defaults to 8 random characters.
	NewSuffix func() string
	// Jobs, when set, gets after every poll each runner's address and the
	// repository ("owner/name") it is running a job for, empty until its job
	// starts. The cache scopes requests with it.
	Jobs   func(byAddr map[string]string)
	Logger *slog.Logger
}

type tracked struct {
	id   int
	busy bool
	addr string
	repo string
}

// Scaler implements listener.Scaler. The listener never calls Scale concurrently,
// so its state needs no lock.
type Scaler struct {
	cfg      Config
	github   GitHub
	backend  Backend
	assigned int
	runners  map[string]*tracked
}

var _ listener.Scaler = (*Scaler)(nil)

// New returns a Scaler with no runners tracked; the first Scale adopts any still running.
func New(github GitHub, backend Backend, cfg Config) *Scaler {
	if cfg.NewSuffix == nil {
		cfg.NewSuffix = func() string { return strings.ToLower(rand.Text()[:8]) }
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &Scaler{cfg: cfg, github: github, backend: backend, runners: map[string]*tracked{}}
}

// Scale handles one poll. msg is nil when the long poll timed out; the scaler
// then converges on the last statistics it saw.
func (s *Scaler) Scale(ctx context.Context, msg *scaleset.RunnerScaleSetMessage) error {
	if msg != nil {
		if err := s.handle(ctx, msg); err != nil {
			return err
		}
	}
	if err := s.reconcile(ctx); err != nil {
		return err
	}
	if err := s.converge(ctx); err != nil {
		return err
	}
	return s.publishJobs(ctx)
}

// publishJobs lists runners again before reporting jobs: a runner that exited
// during converge may have handed its address to a runner just started.
func (s *Scaler) publishJobs(ctx context.Context) error {
	if s.cfg.Jobs == nil {
		return nil
	}
	if err := s.reconcile(ctx); err != nil {
		return err
	}
	byAddr := map[string]string{}
	for _, r := range s.runners {
		if r.addr != "" {
			byAddr[r.addr] = r.repo
		}
	}
	s.cfg.Jobs(byAddr)
	return nil
}

// Runners returns the names of the runners the scaler tracks, sorted. Like
// Scale, it must not be called concurrently with Scale.
func (s *Scaler) Runners() []string {
	return slices.Sorted(maps.Keys(s.runners))
}

func (s *Scaler) handle(ctx context.Context, msg *scaleset.RunnerScaleSetMessage) error {
	// Acquire first so jobs are assigned early. Acquiring twice is a no-op, so a
	// redelivered message is safe.
	if len(msg.JobAvailableMessages) > 0 {
		ids := make([]int64, 0, len(msg.JobAvailableMessages))
		for _, job := range msg.JobAvailableMessages {
			ids = append(ids, job.RunnerRequestID)
		}
		if _, err := s.github.AcquireJobs(ctx, ids); err != nil {
			return fmt.Errorf("acquiring jobs: %w", err)
		}
	}
	for _, job := range msg.JobStartedMessages {
		if r, ok := s.runners[job.RunnerName]; ok {
			r.busy = true
			r.repo = job.OwnerName + "/" + job.RepositoryName
		}
	}
	for _, job := range msg.JobCompletedMessages {
		if _, ok := s.runners[job.RunnerName]; !ok {
			continue
		}
		if err := s.backend.Remove(ctx, job.RunnerName); err != nil {
			return fmt.Errorf("removing runner %s after its job: %w", job.RunnerName, err)
		}
		delete(s.runners, job.RunnerName)
		s.cfg.Logger.Info("runner finished", "runner", job.RunnerName, "result", job.Result)
	}
	if msg.Statistics != nil {
		s.assigned = msg.Statistics.TotalAssignedJobs
	}
	return nil
}

// reconcile matches tracked runners to what the backend is running: it forgets
// runners that exited and adopts ones left over from a previous run.
func (s *Scaler) reconcile(ctx context.Context) error {
	running, err := s.backend.List(ctx)
	if err != nil {
		return fmt.Errorf("listing runners: %w", err)
	}
	live := make(map[string]bool, len(running))
	for _, r := range running {
		live[r.Name] = true
		t, ok := s.runners[r.Name]
		if !ok {
			t = &tracked{id: r.ID}
			s.runners[r.Name] = t
			s.cfg.Logger.Info("adopted running runner", "runner", r.Name)
		}
		t.addr = r.Addr
	}
	for name, r := range s.runners {
		if live[name] {
			continue
		}
		delete(s.runners, name)
		// Ephemeral runners deregister after their job; one that exited before
		// taking a job leaves an offline registration behind.
		if !r.busy {
			s.deregister(ctx, name, r.id)
		}
		s.cfg.Logger.Info("runner exited", "runner", name)
	}
	return nil
}

func (s *Scaler) converge(ctx context.Context) error {
	desired := min(s.cfg.MaxRunners, s.cfg.MinRunners+s.assigned)
	for len(s.runners) < desired {
		if err := s.start(ctx); err != nil {
			return err
		}
	}
	for name, r := range s.runners {
		if len(s.runners) <= desired {
			break
		}
		if r.busy {
			continue
		}
		// GitHub refuses to remove a runner that is running a job, which makes
		// this safe even when the JobStarted message hasn't arrived yet. Any
		// failure is retried on the next poll.
		if err := s.github.RemoveRunner(ctx, int64(r.id)); err != nil {
			s.cfg.Logger.Info("keeping runner GitHub would not remove", "runner", name, "error", err)
			continue
		}
		if err := s.backend.Remove(ctx, name); err != nil {
			return fmt.Errorf("removing idle runner %s: %w", name, err)
		}
		delete(s.runners, name)
		s.cfg.Logger.Info("removed idle runner", "runner", name)
	}
	return nil
}

func (s *Scaler) start(ctx context.Context) error {
	name := s.cfg.Name + "-" + s.cfg.NewSuffix()
	jit, err := s.github.GenerateJitRunnerConfig(ctx, &scaleset.RunnerScaleSetJitRunnerSetting{Name: name}, s.cfg.ScaleSetID)
	if err != nil {
		return fmt.Errorf("generating JIT config for %s: %w", name, err)
	}
	if jit.Runner == nil {
		return fmt.Errorf("generating JIT config for %s: response has no runner", name)
	}
	runner := Runner{Name: name, ID: jit.Runner.ID, JITConfig: jit.EncodedJITConfig}
	if err := s.backend.Start(ctx, runner); err != nil {
		s.deregister(ctx, name, runner.ID)
		return fmt.Errorf("starting runner %s: %w", name, err)
	}
	s.runners[name] = &tracked{id: runner.ID}
	s.cfg.Logger.Info("started runner", "runner", name)
	return nil
}

// deregister is best effort: a leftover offline registration is clutter, not a fault.
func (s *Scaler) deregister(ctx context.Context, name string, id int) {
	if id == 0 {
		return
	}
	if err := s.github.RemoveRunner(ctx, int64(id)); err != nil {
		s.cfg.Logger.Warn("could not deregister runner", "runner", name, "error", err)
	}
}
