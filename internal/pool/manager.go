package pool

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/actions/scaleset/listener"

	"github.com/thoughts-on-things/freelane-ci/internal/github"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

// GitHub is the slice of the GitHub App the pools use.
type GitHub interface {
	EnsureScaleSet(ctx context.Context, scope string, runnerGroupID int, name string) (int64, error)
	RemoveRunner(ctx context.Context, scope string, runnerID int64) error
	OpenSession(ctx context.Context, scope string, scaleSetID int64, owner string) (Session, error)
	WorkflowRun(ctx context.Context, scope, repo string, id int64) (github.Run, error)
}

// Session is a scale set message session. Only one is open per scale set.
type Session interface {
	listener.Client
	Close(ctx context.Context) error
}

// Timing paces leases and convergence.
type Timing struct {
	// LeaseTTL is how long a pool's lease lasts without renewal. A replica
	// that dies hands its pools over after at most this long.
	LeaseTTL time.Duration
	// Converge is how often a listening replica converges with nothing to wake it.
	Converge time.Duration
}

// DefaultTiming renews leases three times per TTL.
var DefaultTiming = Timing{LeaseTTL: 30 * time.Second, Converge: 10 * time.Second}

// Manager competes for every pool's lease and listens to the pools it holds.
type Manager struct {
	store  *store.Store
	github GitHub
	// holder identifies this replica in leases and message sessions.
	holder string
	timing Timing
	now    func() time.Time
	logger *slog.Logger
}

func NewManager(s *store.Store, gh GitHub, holder string, timing Timing, now func() time.Time, logger *slog.Logger) *Manager {
	return &Manager{store: s, github: gh, holder: holder, timing: timing, now: now, logger: logger}
}

// Run serves every pool in the store until ctx ends. Workstation pools come
// and go as owners add and remove machines, so it competes for new pools as
// they appear and stops listening to removed ones.
func (m *Manager) Run(ctx context.Context) {
	changed, stop := m.store.SubscribeFleet()
	defer stop()
	tick := time.NewTicker(m.timing.Converge)
	defer tick.Stop()
	var running sync.WaitGroup
	defer running.Wait()
	serving := map[string]context.CancelFunc{}
	defer func() {
		for _, cancel := range serving {
			cancel()
		}
	}()
	for {
		pools, err := m.store.ListPools(ctx)
		if err != nil && ctx.Err() == nil {
			m.logger.Error("listing pools", "error", err)
		}
		if err == nil {
			want := map[string]bool{}
			for _, p := range pools {
				want[p.Name] = true
				if serving[p.Name] == nil {
					poolCtx, cancel := context.WithCancel(ctx)
					serving[p.Name] = cancel
					running.Go(func() { m.compete(poolCtx, p.Name) })
				}
			}
			for name, cancel := range serving {
				if !want[name] {
					cancel()
					delete(serving, name)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-tick.C:
		}
	}
}

func leaseName(pool string) string { return "pool:" + pool }

// compete takes the pool's lease whenever it is free and listens while it holds it.
func (m *Manager) compete(ctx context.Context, name string) {
	retry := time.NewTicker(m.timing.LeaseTTL / 3)
	defer retry.Stop()
	for {
		got, err := m.acquire(ctx, name)
		if err != nil && ctx.Err() == nil {
			m.logger.Error("acquiring pool lease", "pool", name, "error", err)
		}
		if got {
			m.logger.Info("listening for jobs", "pool", name)
			err := m.hold(ctx, name)
			if ctx.Err() != nil {
				release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				_ = m.store.ReleaseLease(release, leaseName(name), m.holder)
				cancel()
				return
			}
			m.logger.Error("stopped listening for jobs", "pool", name, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-retry.C:
		}
	}
}

// acquire takes or renews the pool's lease. It gives up before the lease
// could expire, so a hung database call can't leave this replica listening
// after another took over.
func (m *Manager) acquire(ctx context.Context, name string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, m.timing.LeaseTTL/3)
	defer cancel()
	return m.store.AcquireLease(ctx, leaseName(name), m.holder, m.timing.LeaseTTL)
}

// hold listens to the pool while renewing its lease. It returns when the
// lease is lost or listening fails.
func (m *Manager) hold(ctx context.Context, name string) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		renew := time.NewTicker(m.timing.LeaseTTL / 3)
		defer renew.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-renew.C:
			}
			got, err := m.acquire(ctx, name)
			if err != nil {
				cancel(fmt.Errorf("renewing the lease: %w", err))
				return
			}
			if !got {
				cancel(errors.New("another replica took the lease"))
				return
			}
		}
	}()
	err := m.listen(ctx, name)
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return err
}

func (m *Manager) listen(ctx context.Context, name string) error {
	p, err := m.store.GetPool(ctx, name)
	if err != nil {
		return err
	}
	if p.ScaleSetID == 0 {
		if p.ScaleSetID, err = m.github.EnsureScaleSet(ctx, p.Scope, p.RunnerGroupID, p.Name); err != nil {
			return err
		}
		if err := m.store.SetScaleSetID(ctx, p.Name, p.ScaleSetID); err != nil {
			return err
		}
	}
	session, err := m.github.OpenSession(ctx, p.Scope, p.ScaleSetID, m.holder)
	if err != nil {
		return err
	}
	defer func() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := session.Close(closing); err != nil {
			m.logger.Warn("closing message session", "pool", name, "error", err)
		}
	}()
	poller, err := listener.New(session, listener.Config{
		ScaleSetID: int(p.ScaleSetID),
		MaxRunners: p.MaxRunners,
		Logger:     m.logger.With("pool", name),
	})
	if err != nil {
		return fmt.Errorf("creating listener: %w", err)
	}
	scaler := NewScaler(p, m.store, m.github, session, m.now, m.logger)
	go m.converge(ctx, scaler)
	// Runners are left running when listening stops: they finish their jobs,
	// and whichever replica listens next takes them over from the database.
	return poller.Run(ctx, scaler)
}

// converge runs Converge after every fleet change and on a timer, so new
// agents and exited runners are acted on without waiting for GitHub.
func (m *Manager) converge(ctx context.Context, s *Scaler) {
	changed, stop := m.store.SubscribeFleet()
	defer stop()
	tick := time.NewTicker(m.timing.Converge)
	defer tick.Stop()
	for {
		if err := s.Converge(ctx); err != nil && ctx.Err() == nil {
			m.logger.Error("converging pool", "pool", s.pool.Name, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-s.wake:
		case <-tick.C:
		}
	}
}
