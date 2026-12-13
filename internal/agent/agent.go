// Package agent runs a node's runners for the control plane. It dials out,
// so a node needs no open ports: one long-lived stream brings commands, and
// unary reports tell the control plane which containers exist.
package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/engine"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

const (
	defaultMaxBackoff = 30 * time.Second
	// missedPings is how many ping intervals of silence end a stream that a
	// proxy or a dead connection left hanging.
	missedPings = 3
)

// Engine runs runner containers.
type Engine interface {
	Start(context.Context, engine.Runner) error
	Remove(ctx context.Context, name string) error
	List(context.Context) ([]engine.Container, error)
}

// Config sets up an Agent.
type Config struct {
	Client freelanev1connect.AgentServiceClient
	Engine Engine
	// Offer is what the agent announces on every connection.
	Offer *freelanev1.ConnectRequest
	// Observe, when set, sees the containers after every listing. The cache
	// uses it to tell runners apart by address.
	Observe func([]engine.Container)
	// Away, when set, says before every report whether the machine should
	// take no new jobs, such as a laptop on battery.
	Away func(context.Context) freelanev1.Away
	// Busy, when set, hears after every report whether any runner exists, so
	// a workstation stays awake while it has jobs.
	Busy func(bool)
	// Owner, set on a workstation, is the only login whose runners it starts:
	// it refuses any other, whatever the control plane sends.
	Owner string
	// MaxBackoff caps the wait between reconnects. Defaults to 30s.
	MaxBackoff time.Duration
	Logger     *slog.Logger
}

// Agent carries out the control plane's commands.
type Agent struct {
	cfg     Config
	trigger chan struct{}
	work    sync.WaitGroup

	mu sync.Mutex
	// starting holds runners whose start is under way, failed those whose
	// start failed since the last report.
	starting    map[string]bool
	failed      []string
	reportEvery time.Duration
}

// New returns an Agent.
func New(cfg Config) *Agent {
	if cfg.MaxBackoff == 0 {
		cfg.MaxBackoff = defaultMaxBackoff
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &Agent{cfg: cfg, trigger: make(chan struct{}, 1), starting: map[string]bool{}, reportEvery: protocol.ReportEvery}
}

// Run serves the control plane until ctx ends, or until the control plane
// refuses the agent for good, such as when its credential was revoked or its
// offer names a pool the control plane lacks. Runners keep running when the
// agent stops; the next agent on the node adopts them.
func (a *Agent) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancelCause(ctx)
	var loops sync.WaitGroup
	loops.Go(func() { cancel(a.stream(ctx)) })
	loops.Go(func() { cancel(a.reports(ctx)) })
	<-ctx.Done()
	loops.Wait()
	a.work.Wait()
	if err := context.Cause(ctx); !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// stream keeps the command stream open, reconnecting with backoff.
func (a *Agent) stream(ctx context.Context) error {
	first := min(time.Second, a.cfg.MaxBackoff)
	backoff := first
	for {
		received, err := a.connect(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if permanent(err) {
			return fmt.Errorf("the control plane refused this agent: %w", err)
		}
		if received {
			backoff = first
		}
		a.cfg.Logger.Warn("control plane stream ended; reconnecting", "error", err, "in", backoff)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, a.cfg.MaxBackoff)
	}
}

// connect runs one stream and reports whether any command arrived on it.
// Work it starts runs on ctx, so a dropped stream doesn't cut a pull short.
func (a *Agent) connect(ctx context.Context) (bool, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := a.cfg.Client.Connect(streamCtx, connect.NewRequest(a.cfg.Offer))
	if err != nil {
		return false, err
	}
	defer func() { _ = stream.Close() }()

	watchdog := time.AfterFunc(missedPings*a.interval(), cancel)
	defer watchdog.Stop()
	received := false
	for stream.Receive() {
		watchdog.Reset(missedPings * a.interval())
		switch c := stream.Msg().Command.(type) {
		case *freelanev1.ConnectResponse_Start:
			a.work.Go(func() { a.start(ctx, c.Start) })
		case *freelanev1.ConnectResponse_Remove:
			a.work.Go(func() { a.remove(ctx, c.Remove.Name) })
		case *freelanev1.ConnectResponse_Ping:
			if every := c.Ping.GetReportEvery().AsDuration(); every > 0 {
				a.mu.Lock()
				a.reportEvery = every
				a.mu.Unlock()
			}
			if !received {
				a.cfg.Logger.Info("connected to the control plane")
				a.reportSoon()
			}
		}
		received = true
	}
	if err := stream.Err(); err != nil {
		return received, err
	}
	return received, errors.New("stream closed")
}

func (a *Agent) start(ctx context.Context, s *freelanev1.StartRunner) {
	a.mu.Lock()
	a.starting[s.Name] = true
	a.mu.Unlock()
	var err error
	if a.cfg.Owner != "" && !strings.EqualFold(s.Owner, a.cfg.Owner) {
		err = fmt.Errorf("this is %s's workstation, so it won't run %q's runner", a.cfg.Owner, s.Owner)
	} else {
		err = a.cfg.Engine.Start(ctx, engine.Runner{
			Name: s.Name, Pool: s.Pool, Image: s.Image, JITConfig: s.JitConfig, NanoCPUs: s.NanoCpus, Memory: s.MemoryBytes,
			OS: s.Os, Owner: cmp.Or(a.cfg.Owner, s.Owner),
		})
	}
	a.mu.Lock()
	delete(a.starting, s.Name)
	if err != nil {
		a.failed = append(a.failed, s.Name)
	}
	a.mu.Unlock()
	if err != nil {
		a.cfg.Logger.Error("could not start runner", "runner", s.Name, "pool", s.Pool, "error", err)
	} else {
		a.cfg.Logger.Info("started runner", "runner", s.Name, "pool", s.Pool)
	}
	a.reportSoon()
}

func (a *Agent) remove(ctx context.Context, name string) {
	if err := a.cfg.Engine.Remove(ctx, name); err != nil {
		a.cfg.Logger.Error("could not remove runner", "runner", name, "error", err)
		return
	}
	a.cfg.Logger.Info("removed runner", "runner", name)
	a.reportSoon()
}

// reports sends a report after every change and at the control plane's interval.
func (a *Agent) reports(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-a.trigger:
		case <-time.After(a.interval()):
		}
		err := a.report(ctx)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case connect.CodeOf(err) == connect.CodeUnauthenticated:
			return fmt.Errorf("the control plane refused this agent: %w", err)
		case err != nil:
			a.cfg.Logger.Warn("report failed", "error", err)
		}
	}
}

func (a *Agent) report(ctx context.Context) error {
	// Read before listing, so a start that finishes in between shows up as a
	// container rather than in neither list.
	a.mu.Lock()
	starting := slices.Sorted(maps.Keys(a.starting))
	a.mu.Unlock()
	containers, err := a.cfg.Engine.List(ctx)
	if err != nil {
		return err
	}
	if a.cfg.Observe != nil {
		a.cfg.Observe(containers)
	}
	names := make([]string, len(containers))
	for i, c := range containers {
		names[i] = c.Name
	}
	if a.cfg.Busy != nil {
		a.cfg.Busy(len(names)+len(starting) > 0)
	}
	away := freelanev1.Away_AWAY_UNSPECIFIED
	if a.cfg.Away != nil {
		away = a.cfg.Away(ctx)
	}
	a.mu.Lock()
	failed := a.failed
	a.failed = nil
	a.mu.Unlock()

	resp, err := a.cfg.Client.Report(ctx, connect.NewRequest(&freelanev1.ReportRequest{Runners: names, Starting: starting, Failed: failed, Away: away}))
	if err != nil {
		a.mu.Lock()
		a.failed = append(failed, a.failed...)
		a.mu.Unlock()
		return fmt.Errorf("reporting: %w", err)
	}
	for _, name := range resp.Msg.Remove {
		a.work.Go(func() { a.remove(ctx, name) })
	}
	return nil
}

func (a *Agent) reportSoon() {
	select {
	case a.trigger <- struct{}{}:
	default: // a report is already due
	}
}

func (a *Agent) interval() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reportEvery
}

// permanent reports whether an error means retrying can't help until an
// operator changes something.
func permanent(err error) bool {
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated, connect.CodePermissionDenied, connect.CodeInvalidArgument,
		connect.CodeNotFound, connect.CodeFailedPrecondition:
		return true
	}
	return false
}
