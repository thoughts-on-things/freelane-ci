// Package pool runs each runner pool: one control plane replica at a time
// listens to the pool's scale set, records its jobs and places runners on the
// agents that serve it.
package pool

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/actions/scaleset"
	"github.com/actions/scaleset/listener"

	"github.com/thoughts-on-things/freelane-ci/internal/github"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

// Scaler implements listener.Scaler for one pool.
type Scaler struct {
	pool    store.Pool
	store   *store.Store
	github  GitHub
	session listener.Client
	now     func() time.Time
	newName func() string
	logger  *slog.Logger

	// retryEvery is the first wait before Scale retries a failed step.
	retryEvery time.Duration

	mu       sync.Mutex
	assigned int
	// counted is set once GitHub sent statistics, before which assigned
	// means nothing and no runner is removed.
	counted bool
	// wake tells the converge loop that Scale learned something.
	wake chan struct{}
}

const maxScaleRetry = 30 * time.Second

var _ listener.Scaler = (*Scaler)(nil)

// NewScaler returns a Scaler for pool, which must have its scale set ID.
func NewScaler(p store.Pool, s *store.Store, gh GitHub, session listener.Client, now func() time.Time, logger *slog.Logger) *Scaler {
	return &Scaler{
		pool:       p,
		store:      s,
		github:     gh,
		session:    session,
		now:        now,
		newName:    func() string { return p.Name + "-" + strings.ToLower(rand.Text()[:8]) },
		logger:     logger,
		retryEvery: time.Second,
		wake:       make(chan struct{}, 1),
	}
}

// Scale records a message's jobs and acquires the available ones. msg is nil
// when the long poll timed out. Converge acts on what Scale learned.
//
// A failed step is retried until it works or ctx ends, which is when this
// replica loses the pool's lease: returning the error would close the message
// session and lose the message, and with it a job's start or end.
func (s *Scaler) Scale(ctx context.Context, msg *scaleset.RunnerScaleSetMessage) error {
	if msg == nil {
		return nil
	}
	if err := s.retry(ctx, func() error { return s.handle(ctx, msg) }); err != nil {
		return err
	}
	if msg.Statistics != nil {
		s.mu.Lock()
		s.assigned = msg.Statistics.TotalAssignedJobs
		s.counted = true
		s.mu.Unlock()
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

// handle records a message's jobs and acquires the available ones. Every
// step is idempotent, so a retried or redelivered message is safe.
func (s *Scaler) handle(ctx context.Context, msg *scaleset.RunnerScaleSetMessage) error {
	now := s.now()
	var available []int64
	for _, m := range msg.JobAvailableMessages {
		refusal, err := s.refusal(ctx, m.JobMessageBase)
		if err != nil {
			return err
		}
		result := ""
		if refusal != "" {
			// Not acquiring it keeps GitHub from ever assigning it here.
			result = RefusedResult
			s.logger.Warn("refused a job on a workstation", "pool", s.pool.Name, "owner", s.pool.Owner,
				"repository", m.OwnerName+"/"+m.RepositoryName, "run", m.WorkflowRunID, "reason", refusal)
		} else {
			available = append(available, m.RunnerRequestID)
		}
		if err := s.record(ctx, m.JobMessageBase, false, "", result, now); err != nil {
			return err
		}
	}
	for _, m := range msg.JobAssignedMessages {
		if err := s.record(ctx, m.JobMessageBase, true, "", "", now); err != nil {
			return err
		}
	}
	for _, m := range msg.JobStartedMessages {
		if err := s.record(ctx, m.JobMessageBase, true, m.RunnerName, "", now); err != nil {
			return err
		}
	}
	for _, m := range msg.JobCompletedMessages {
		if err := s.record(ctx, m.JobMessageBase, true, m.RunnerName, cmp.Or(m.Result, "unknown"), now); err != nil {
			return err
		}
		s.logger.Info("job finished", "pool", s.pool.Name, "runner", m.RunnerName, "result", m.Result)
	}
	if len(available) > 0 {
		if _, err := s.session.AcquireJobs(ctx, available); err != nil {
			return fmt.Errorf("acquiring jobs: %w", err)
		}
	}
	return nil
}

// RefusedResult marks a job a workstation turned down because it wasn't its
// owner's own. It stays queued on GitHub until someone cancels it.
const RefusedResult = "refused"

// refusal says why this pool must not take a job, or "" when it may. Shared
// pools take any job; a workstation only its owner's own, read from GitHub so
// no one else's job or secrets ever reach the owner's computer.
func (s *Scaler) refusal(ctx context.Context, m scaleset.JobMessageBase) (string, error) {
	if s.pool.Owner == "" {
		return "", nil
	}
	run, err := s.github.WorkflowRun(ctx, s.pool.Scope, m.OwnerName+"/"+m.RepositoryName, m.WorkflowRunID)
	switch {
	case errors.Is(err, github.ErrNotFound):
		return "GitHub has no such run", nil
	case errors.Is(err, github.ErrForbidden):
		return "the GitHub App can't read the run: give it repository Actions and Pull requests read", nil
	}
	if err != nil {
		return "", err
	}
	return ownerRefusal(s.pool.Owner, run), nil
}

// retry runs step until it succeeds or ctx ends, doubling the wait between tries.
func (s *Scaler) retry(ctx context.Context, step func() error) error {
	wait := s.retryEvery
	for {
		err := step()
		if err == nil || ctx.Err() != nil {
			return err
		}
		s.logger.Error("handling scale set message; retrying", "pool", s.pool.Name, "error", err, "in", wait)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
		wait = min(wait*2, maxScaleRetry)
	}
}

// record saves what a message says about a job. assigned is false for
// JobAvailable, which comes before GitHub assigns the job to the pool.
func (s *Scaler) record(ctx context.Context, m scaleset.JobMessageBase, assigned bool, runner, result string, now time.Time) error {
	job := store.Job{
		ID:          m.RunnerRequestID,
		Pool:        s.pool.Name,
		Repository:  m.OwnerName + "/" + m.RepositoryName,
		Workflow:    workflowFile(m.JobWorkflowRef),
		Name:        m.JobDisplayName,
		RunID:       m.WorkflowRunID,
		GitHubJobID: m.JobID,
		Event:       m.EventName,
		Runner:      runner,
		QueuedAt:    m.QueueTime,
		AssignedAt:  m.ScaleSetAssignTime,
		StartedAt:   m.RunnerAssignTime,
		Result:      result,
	}
	if result != "" {
		job.FinishedAt = cmp.Or(m.FinishTime, now)
	}
	if runner != "" && job.StartedAt.IsZero() {
		job.StartedAt = now
	}
	if assigned && job.AssignedAt.IsZero() {
		job.AssignedAt = now
	}
	if err := s.store.RecordJob(ctx, job, now); err != nil {
		return fmt.Errorf("recording job %d: %w", m.RunnerRequestID, err)
	}
	return nil
}

// workflowFile turns "owner/repo/.github/workflows/ci.yml@refs/heads/main" into "ci.yml".
func workflowFile(ref string) string {
	file, _, _ := strings.Cut(ref, "@")
	if file == "" {
		return ""
	}
	return path.Base(file)
}

// Desired is how many runners a pool wants: the warm minimum plus one per
// assigned job, within its maximum.
func Desired(minRunners, maxRunners, assigned int) int {
	return min(maxRunners, minRunners+assigned)
}

// PickAgent returns the available agent serving p with the most room, or
// false when none has any.
func PickAgent(p store.Pool, agents []store.Agent, used store.Usage, now time.Time) (string, bool) {
	best, bestFree := "", 0
	for _, a := range agents {
		if !a.Serves(p, now) {
			continue
		}
		// Ties go to the first by name, so placement is stable.
		if free := used.Room(a, p); free > bestFree {
			best, bestFree = a.ID, free
		}
	}
	return best, best != ""
}

// Converge places or removes runners until the pool has as many as it wants.
// Runners that may still pick up a job are never removed, and none are until
// GitHub has said how many jobs the pool has. While registrations fail, it
// waits out the pool's backoff before placing more.
func (s *Scaler) Converge(ctx context.Context) error {
	s.mu.Lock()
	want, counted := Desired(s.pool.MinRunners, s.pool.MaxRunners, s.assigned), s.counted
	s.mu.Unlock()
	runners, err := s.store.PoolRunners(ctx, s.pool.Name)
	if err != nil {
		return err
	}
	if runners, err = s.evict(ctx, runners); err != nil {
		return err
	}
	var active []store.Runner
	for _, r := range runners {
		if r.State != store.RunnerRemoving {
			active = append(active, r)
		}
	}
	switch {
	case len(active) < want:
		p, err := s.store.GetPool(ctx, s.pool.Name)
		if err != nil {
			return err
		}
		if s.now().Before(p.StartRetryAt) {
			return nil
		}
		return s.place(ctx, want-len(active))
	case len(active) > want && counted:
		return s.shrink(ctx, active, len(active)-want)
	}
	return nil
}

// usage counts every agent's runners, of every pool.
func (s *Scaler) usage(ctx context.Context) (store.Usage, error) {
	runners, err := s.store.ListRunners(ctx)
	if err != nil {
		return nil, err
	}
	return store.CountRunners(runners), nil
}

// evict removes runners that haven't taken a job from agents that are online
// but no longer serve the pool, such as a workstation its owner paused or
// unplugged, so the job goes to a machine that does. It returns the runners
// that stay.
func (s *Scaler) evict(ctx context.Context, runners []store.Runner) ([]store.Runner, error) {
	agents, err := s.store.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	leaving := map[string]bool{}
	for _, a := range agents {
		if a.Online(now) && !a.Serves(s.pool, now) {
			leaving[a.ID] = true
		}
	}
	var kept []store.Runner
	for _, r := range runners {
		if !leaving[r.AgentID] || !s.removeUnused(ctx, r, now) {
			kept = append(kept, r)
		}
	}
	return kept, nil
}

// removeUnused removes a runner that hasn't started a job, and reports
// whether it did.
func (s *Scaler) removeUnused(ctx context.Context, r store.Runner, now time.Time) bool {
	switch r.State {
	case store.RunnerPending:
	case store.RunnerIdle:
		// GitHub refuses to remove a runner that is running a job, which makes
		// this safe even before its JobStarted message arrives.
		if err := s.github.RemoveRunner(ctx, s.pool.Scope, r.GitHubRunnerID); err != nil {
			s.logger.Info("keeping runner GitHub would not remove", "runner", r.Name, "error", err)
			return false
		}
	default:
		return false
	}
	moved, err := s.store.MarkRemoving(ctx, r.Name, r.State, now)
	if err != nil {
		s.logger.Error("marking runner for removal", "runner", r.Name, "error", err)
		return false
	}
	return moved
}

func (s *Scaler) place(ctx context.Context, n int) error {
	agents, err := s.store.ListAgents(ctx)
	if err != nil {
		return err
	}
	used, err := s.usage(ctx)
	if err != nil {
		return err
	}
	for n > 0 {
		now := s.now()
		agent, ok := PickAgent(s.pool, agents, used, now)
		if !ok {
			// The dashboard shows the pool as short of agents.
			return nil
		}
		name := s.newName()
		err := s.store.PlaceRunner(ctx, store.Runner{Name: name, Pool: s.pool.Name, AgentID: agent}, now)
		switch {
		case errors.Is(err, store.ErrNoRoom):
			// The offer, availability or slot count changed. Try other agents this pass.
			agents = slices.DeleteFunc(agents, func(a store.Agent) bool { return a.ID == agent })
			continue
		case errors.Is(err, store.ErrConflict):
			continue
		case err != nil:
			return err
		}
		if used[agent] == nil {
			used[agent] = map[string]int{}
		}
		used[agent][s.pool.Name]++
		n--
		s.logger.Info("placed runner", "pool", s.pool.Name, "runner", name, "agent", agent)
	}
	return nil
}

// shrink removes up to n runners: unstarted ones first, then idle ones that
// GitHub agrees to deregister.
func (s *Scaler) shrink(ctx context.Context, active []store.Runner, n int) error {
	order := map[store.RunnerState]int{store.RunnerPending: 0, store.RunnerIdle: 1}
	slices.SortStableFunc(active, func(a, b store.Runner) int {
		return cmp.Compare(order[a.State], order[b.State])
	})
	now := s.now()
	for _, r := range active {
		if n == 0 {
			return nil
		}
		if s.removeUnused(ctx, r, now) {
			n--
			s.logger.Info("removing unneeded runner", "pool", s.pool.Name, "runner", r.Name)
		}
	}
	return nil
}
