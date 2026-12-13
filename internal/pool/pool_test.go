package pool

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/actions/scaleset"
	"github.com/google/uuid"

	"github.com/thoughts-on-things/freelane-ci/internal/github"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
)

var (
	t0   = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	must = storetest.Must
)

func TestDesired(t *testing.T) {
	cases := []struct{ min, max, assigned, want int }{
		{0, 3, 0, 0}, {1, 3, 0, 1}, {1, 3, 1, 2}, {0, 3, 5, 3}, {2, 2, 4, 2},
	}
	for _, c := range cases {
		if got := Desired(c.min, c.max, c.assigned); got != c.want {
			t.Errorf("Desired(%d, %d, %d) = %d, want %d", c.min, c.max, c.assigned, got, c.want)
		}
	}
}

func TestPickAgent(t *testing.T) {
	p := store.Pool{Name: "arm", Arch: "arm64"}
	seen := t0.Add(-time.Second)
	agents := []store.Agent{
		{ID: "x86", Arch: "amd64", Slots: 9, Pools: []string{"arm"}, LastSeenAt: seen},
		{ID: "offline", Arch: "arm64", Slots: 9, Pools: []string{"arm"}, LastSeenAt: t0.Add(-time.Hour)},
		{ID: "other-pool", Arch: "arm64", Slots: 9, Pools: []string{"x"}, LastSeenAt: seen},
		{ID: "small", Arch: "arm64", Slots: 2, Pools: []string{"arm"}, LastSeenAt: seen},
		{ID: "big", Arch: "arm64", Slots: 4, Pools: []string{"arm", "x"}, LastSeenAt: seen},
	}
	pick := func(used store.Usage) string {
		id, _ := PickAgent(p, agents, used, t0)
		return id
	}
	if got := pick(nil); got != "big" {
		t.Errorf("picked %q, want the agent with the most free slots", got)
	}
	if got := pick(store.Usage{"big": {"x": 3}}); got != "small" {
		t.Errorf("picked %q, want small once big has one slot left", got)
	}
	if got := pick(store.Usage{"big": {"arm": 4}, "small": {"arm": 2}}); got != "" {
		t.Errorf("picked %q, want none when every agent is full", got)
	}
}

func TestPickAgentForWorkstations(t *testing.T) {
	p := store.Pool{Name: "octocat-macos26-arm64", Arch: "arm64", Owner: "octocat", OS: "macos"}
	seen := t0.Add(-time.Second)
	mac := func(id, owner string) store.Agent {
		return store.Agent{ID: id, Owner: owner, Arch: "arm64", Slots: 4, Pools: []string{p.Name}, PoolSlots: map[string]int{p.Name: 2}, LastSeenAt: seen}
	}
	cases := []struct {
		name  string
		agent store.Agent
		used  store.Usage
		want  bool
	}{
		{"owner's machine", mac("m", "octocat"), nil, true},
		{"someone else's machine", mac("m", "hubot"), nil, false},
		{"a server", mac("m", ""), nil, false},
		{"on battery", func() store.Agent { a := mac("m", "octocat"); a.Away = store.AwayOnBattery; return a }(), nil, false},
		{"paused", func() store.Agent { a := mac("m", "octocat"); a.PausedUntil = t0.Add(time.Hour); return a }(), nil, false},
		{"pause over", func() store.Agent { a := mac("m", "octocat"); a.PausedUntil = t0; return a }(), nil, true},
		{"pool's guests full though slots are free", mac("m", "octocat"), store.Usage{"m": {p.Name: 2}}, false},
		{"other guests fill the slots", mac("m", "octocat"), store.Usage{"m": {"octocat-linux2404-arm64": 4}}, false},
	}
	for _, c := range cases {
		_, got := PickAgent(p, []store.Agent{c.agent}, c.used, t0)
		if got != c.want {
			t.Errorf("%s: picked = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestWorkflowFile(t *testing.T) {
	if got := workflowFile("my-org/app/.github/workflows/ci.yml@refs/heads/main"); got != "ci.yml" {
		t.Fatalf("workflowFile = %q", got)
	}
	if got := workflowFile(""); got != "" {
		t.Fatalf("workflowFile(\"\") = %q", got)
	}
}

// fakeGitHub records removals and refuses the runner IDs in busy.
type fakeGitHub struct {
	mu       sync.Mutex
	removed  []int64
	busy     map[int64]bool
	sessions chan *fakeSession
	runs     map[int64]github.Run
}

func (f *fakeGitHub) WorkflowRun(_ context.Context, _, _ string, id int64) (github.Run, error) {
	run, ok := f.runs[id]
	if !ok {
		return github.Run{}, github.ErrNotFound
	}
	return run, nil
}

func (f *fakeGitHub) EnsureScaleSet(context.Context, string, int, string) (int64, error) {
	return 77, nil
}

func (f *fakeGitHub) RemoveRunner(_ context.Context, _ string, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy[id] {
		return errors.New("runner is busy")
	}
	f.removed = append(f.removed, id)
	return nil
}

func (f *fakeGitHub) OpenSession(context.Context, string, int64, string) (Session, error) {
	s := &fakeSession{closed: make(chan struct{})}
	if f.sessions != nil {
		f.sessions <- s
	}
	return s, nil
}

// fakeSession long-polls forever and records acquired jobs. Its first
// failures acquisitions fail.
type fakeSession struct {
	mu       sync.Mutex
	acquired []int64
	failures int
	closed   chan struct{}
}

func (s *fakeSession) GetMessage(ctx context.Context, _, _ int) (*scaleset.RunnerScaleSetMessage, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (s *fakeSession) DeleteMessage(context.Context, int) error { return nil }
func (s *fakeSession) AcquireJobs(_ context.Context, ids []int64) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failures > 0 {
		s.failures--
		return nil, errors.New("GitHub is down")
	}
	s.acquired = append(s.acquired, ids...)
	return ids, nil
}
func (s *fakeSession) Session() scaleset.RunnerScaleSetSession {
	return scaleset.RunnerScaleSetSession{SessionID: uuid.New(), Statistics: &scaleset.RunnerScaleSetStatistic{}}
}
func (s *fakeSession) Close(context.Context) error {
	close(s.closed)
	return nil
}

type fixture struct {
	store  *store.Store
	github *fakeGitHub
	pool   store.Pool
	now    time.Time
}

func newFixture(t *testing.T, p store.Pool) *fixture {
	t.Helper()
	s := storetest.New(t)
	must(t, s.SyncPools(t.Context(), []store.Pool{p}, nil))
	return &fixture{store: s, github: &fakeGitHub{busy: map[int64]bool{}}, pool: p, now: t0}
}

func (f *fixture) agent(t *testing.T, name string, slots int) store.Agent {
	t.Helper()
	ctx := t.Context()
	must(t, f.store.CreateEnrollmentToken(ctx, []byte(name), name, "octocat", t0.Add(time.Hour)))
	a, err := f.store.Enroll(ctx, []byte(name), []byte("c-"+name), "", t0)
	must(t, err)
	must(t, f.store.SaveOffer(ctx, a.ID, store.Offer{Arch: f.pool.Arch, Slots: slots, Pools: []string{f.pool.Name}}, f.now))
	return a
}

func (f *fixture) scaler(session *fakeSession) *Scaler {
	return NewScaler(f.pool, f.store, f.github, session, func() time.Time { return f.now }, slog.New(slog.DiscardHandler))
}

func (f *fixture) runners(t *testing.T) map[string]store.Runner {
	t.Helper()
	list, err := f.store.PoolRunners(t.Context(), f.pool.Name)
	must(t, err)
	byName := map[string]store.Runner{}
	for _, r := range list {
		byName[r.Name] = r
	}
	return byName
}

func base(id int64, kind scaleset.MessageType) scaleset.JobMessageBase {
	return scaleset.JobMessageBase{
		JobMessageType:  scaleset.JobMessageType{MessageType: kind},
		RunnerRequestID: id, OwnerName: "my-org", RepositoryName: "app",
		JobID:          "job-guid",
		JobWorkflowRef: "my-org/app/.github/workflows/ci.yml@refs/heads/main", JobDisplayName: "test",
		WorkflowRunID: 9, EventName: "push", QueueTime: t0.Add(-time.Minute),
	}
}

func TestScaleRecordsJobsAndAcquiresThem(t *testing.T) {
	f := newFixture(t, store.Pool{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 3, ScaleSetID: 77})
	session := &fakeSession{}
	s := f.scaler(session)
	ctx := t.Context()

	msg := &scaleset.RunnerScaleSetMessage{
		JobAvailableMessages: []*scaleset.JobAvailable{{JobMessageBase: base(1, scaleset.MessageTypeJobAvailable)}},
		Statistics:           &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 1},
	}
	// Redelivery must be harmless.
	must(t, s.Scale(ctx, msg))
	must(t, s.Scale(ctx, msg))
	if !slices.Equal(session.acquired, []int64{1, 1}) {
		t.Fatalf("acquired = %v", session.acquired)
	}
	job, err := f.store.GetJob(ctx, 1)
	must(t, err)
	if job.Repository != "my-org/app" || job.Workflow != "ci.yml" || job.Pool != "pool" || job.GitHubJobID != "job-guid" {
		t.Fatalf("job = %+v", job)
	}
	if !job.AssignedAt.IsZero() {
		t.Fatalf("assigned at %v on JobAvailable, want unknown until GitHub assigns it", job.AssignedAt)
	}
	f.now = t0.Add(time.Second)
	assigned := &scaleset.JobAssigned{JobMessageBase: base(1, scaleset.MessageTypeJobAssigned)}
	must(t, s.Scale(ctx, &scaleset.RunnerScaleSetMessage{JobAssignedMessages: []*scaleset.JobAssigned{assigned}}))
	if job, _ = f.store.GetJob(ctx, 1); !job.AssignedAt.Equal(f.now) {
		t.Fatalf("assigned at %v, want %v", job.AssignedAt, f.now)
	}

	completed := &scaleset.JobCompleted{JobMessageBase: base(1, scaleset.MessageTypeJobCompleted), RunnerName: "pool-x", Result: "succeeded"}
	must(t, s.Scale(ctx, &scaleset.RunnerScaleSetMessage{JobCompletedMessages: []*scaleset.JobCompleted{completed}}))
	job, err = f.store.GetJob(ctx, 1)
	must(t, err)
	if job.Result != "succeeded" || job.FinishedAt.IsZero() {
		t.Fatalf("finished job = %+v", job)
	}
}

func TestWorkstationsAcquireOnlyTheirOwnersJobs(t *testing.T) {
	f := newFixture(t, store.Pool{Name: "octocat-linux-amd64", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 3, ScaleSetID: 77})
	f.pool.Owner = "octocat"
	own := github.Run{Event: "push", Actor: "octocat", TriggeringActor: "octocat", Private: true}
	f.github.runs = map[int64]github.Run{
		9:  own,
		10: {Event: "push", Actor: "mona", TriggeringActor: "mona", Private: true},
	}
	session := &fakeSession{}
	ctx := t.Context()
	job := func(id, run int64) *scaleset.JobAvailable {
		m := base(id, scaleset.MessageTypeJobAvailable)
		m.WorkflowRunID = run
		return &scaleset.JobAvailable{JobMessageBase: m}
	}
	// Run 11 is unknown to GitHub, so it fails closed too.
	must(t, f.scaler(session).Scale(ctx, &scaleset.RunnerScaleSetMessage{
		JobAvailableMessages: []*scaleset.JobAvailable{job(1, 9), job(2, 10), job(3, 11)},
	}))
	if !slices.Equal(session.acquired, []int64{1}) {
		t.Fatalf("acquired = %v, want only the owner's job", session.acquired)
	}
	for id, want := range map[int64]string{1: "", 2: RefusedResult, 3: RefusedResult} {
		got, err := f.store.GetJob(ctx, id)
		must(t, err)
		if got.Result != want {
			t.Errorf("job %d result = %q, want %q", id, got.Result, want)
		}
	}
}

func TestConvergePlacesAndShrinks(t *testing.T) {
	f := newFixture(t, store.Pool{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MinRunners: 1, MaxRunners: 4, ScaleSetID: 77})
	small := f.agent(t, "small", 1)
	big := f.agent(t, "big", 2)
	s := f.scaler(&fakeSession{})
	ctx := t.Context()

	// One warm runner plus three assigned jobs, but the agents have three slots.
	must(t, s.Scale(ctx, &scaleset.RunnerScaleSetMessage{Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 3}}))
	must(t, s.Converge(ctx))
	perAgent := map[string]int{}
	for _, r := range f.runners(t) {
		perAgent[r.AgentID]++
		if r.State != store.RunnerPending {
			t.Errorf("%s is %s, want pending", r.Name, r.State)
		}
	}
	if perAgent[big.ID] != 2 || perAgent[small.ID] != 1 {
		t.Fatalf("runners per agent = %v, want every slot used", perAgent)
	}

	// The agents start them; one becomes busy, one GitHub refuses to remove.
	for _, a := range []store.Agent{small, big} {
		claimed, err := f.store.ClaimPending(ctx, a.ID, f.now)
		must(t, err)
		var names []string
		for i, r := range claimed {
			must(t, f.store.RegisterRunner(ctx, r, int64(len(a.Name)*10+i), f.now))
			names = append(names, r.Name)
		}
		_, err = f.store.Reconcile(ctx, a.ID, store.Report{Containers: names}, f.now, time.Minute, time.Hour)
		must(t, err)
	}
	var busy, refused store.Runner
	for _, r := range f.runners(t) {
		switch {
		case busy.Name == "":
			busy = r
		case refused.Name == "":
			refused = r
		}
	}
	must(t, f.store.RecordJob(ctx, store.Job{ID: 5, Pool: "pool", Runner: busy.Name, StartedAt: f.now}, f.now))
	f.github.busy[refused.GitHubRunnerID] = true

	must(t, s.Scale(ctx, &scaleset.RunnerScaleSetMessage{Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 0}}))
	must(t, s.Converge(ctx))
	runners := f.runners(t)
	removing := 0
	for _, r := range runners {
		if r.State == store.RunnerRemoving {
			removing++
		}
	}
	if runners[busy.Name].State != store.RunnerBusy || runners[refused.Name].State != store.RunnerIdle || removing != 1 {
		t.Fatalf("runners = %+v, want busy and refused kept and the third removed", runners)
	}
	if len(f.github.removed) != 1 {
		t.Fatalf("deregistered %v, want one", f.github.removed)
	}
}

func TestConvergeRemovesUnstartedRunnersFirst(t *testing.T) {
	f := newFixture(t, store.Pool{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 2, ScaleSetID: 77})
	f.agent(t, "box", 2)
	s := f.scaler(&fakeSession{})
	ctx := t.Context()
	must(t, s.Scale(ctx, &scaleset.RunnerScaleSetMessage{Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 2}}))
	must(t, s.Converge(ctx))
	must(t, s.Scale(ctx, &scaleset.RunnerScaleSetMessage{Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 0}}))
	must(t, s.Converge(ctx))
	for _, r := range f.runners(t) {
		if r.State != store.RunnerRemoving {
			t.Errorf("%s is %s, want removing", r.Name, r.State)
		}
	}
	if len(f.github.removed) != 0 {
		t.Fatalf("deregistered %v, want nothing: unstarted runners have no registration", f.github.removed)
	}
}

// Returning an error from Scale closes the message session and loses the
// message, and with it a job's start or end. Scale retries instead.
func TestScaleRetriesInsteadOfDroppingAMessage(t *testing.T) {
	f := newFixture(t, store.Pool{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 3, ScaleSetID: 77})
	session := &fakeSession{failures: 2}
	s := f.scaler(session)
	s.retryEvery = time.Millisecond
	msg := &scaleset.RunnerScaleSetMessage{
		JobAvailableMessages: []*scaleset.JobAvailable{{JobMessageBase: base(1, scaleset.MessageTypeJobAvailable)}},
	}
	must(t, s.Scale(t.Context(), msg))
	if !slices.Equal(session.acquired, []int64{1}) {
		t.Fatalf("acquired = %v, want the job once GitHub answered", session.acquired)
	}

	// Losing the lease ends the retries.
	session.failures = 1 << 30
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := s.Scale(ctx, msg); err == nil {
		t.Fatal("Scale succeeded although every try failed")
	}
}

// Until GitHub's first statistics arrive, the scaler can't know how many jobs
// the pool has, so it must not remove runners a restart found.
func TestConvergeKeepsRunnersUntilGitHubCounts(t *testing.T) {
	f := newFixture(t, store.Pool{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 2, ScaleSetID: 77})
	f.agent(t, "box", 2)
	ctx := t.Context()
	before := f.scaler(&fakeSession{})
	must(t, before.Scale(ctx, &scaleset.RunnerScaleSetMessage{Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 2}}))
	must(t, before.Converge(ctx))

	restarted := f.scaler(&fakeSession{})
	must(t, restarted.Converge(ctx))
	for _, r := range f.runners(t) {
		if r.State == store.RunnerRemoving {
			t.Fatalf("%s removed before GitHub sent statistics", r.Name)
		}
	}
	must(t, restarted.Scale(ctx, &scaleset.RunnerScaleSetMessage{Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 0}}))
	must(t, restarted.Converge(ctx))
	for _, r := range f.runners(t) {
		if r.State != store.RunnerRemoving {
			t.Errorf("%s is %s once GitHub says no jobs, want removing", r.Name, r.State)
		}
	}
}

// A failing registration deletes its runner, which would place another at
// once. The pool's backoff paces that.
func TestConvergeWaitsOutTheStartBackoff(t *testing.T) {
	f := newFixture(t, store.Pool{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MinRunners: 1, MaxRunners: 1, ScaleSetID: 77})
	a := f.agent(t, "box", 1)
	ctx := t.Context()
	s := f.scaler(&fakeSession{})
	must(t, s.Converge(ctx))
	claimed, err := f.store.ClaimPending(ctx, a.ID, f.now)
	must(t, err)
	retry, err := f.store.StartFailed(ctx, claimed[0], f.now)
	must(t, err)
	must(t, s.Converge(ctx))
	if len(f.runners(t)) != 0 {
		t.Fatal("placed a runner during the backoff")
	}
	f.now = retry
	must(t, s.Converge(ctx))
	if len(f.runners(t)) != 1 {
		t.Fatal("no runner placed once the backoff ended")
	}
}

func TestManagersShareAPoolThroughItsLease(t *testing.T) {
	p := store.Pool{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 1}
	f := newFixture(t, p)
	f.github.sessions = make(chan *fakeSession, 2)
	timing := Timing{LeaseTTL: 300 * time.Millisecond, Converge: time.Hour}
	logger := slog.New(slog.DiscardHandler)

	ctxA, stopA := context.WithCancel(t.Context())
	doneA := make(chan struct{})
	go func() {
		NewManager(f.store, f.github, "a", timing, time.Now, logger).Run(ctxA)
		close(doneA)
	}()
	first := <-f.github.sessions

	ctxB, stopB := context.WithCancel(t.Context())
	defer stopB()
	go NewManager(f.store, f.github, "b", timing, time.Now, logger).Run(ctxB)
	select {
	case <-f.github.sessions:
		t.Fatal("a second replica listened while the first held the lease")
	case <-time.After(timing.LeaseTTL * 2):
	}

	got, err := f.store.GetPool(t.Context(), "pool")
	must(t, err)
	if got.ScaleSetID != 77 {
		t.Fatalf("scale set ID = %d, want the one the listener registered", got.ScaleSetID)
	}

	stopA()
	<-doneA
	<-first.closed
	select {
	case <-f.github.sessions:
	case <-time.After(5 * time.Second):
		t.Fatal("the second replica did not take over after the first stopped")
	}
}

func TestConvergeSkipsAnAgentThatShrankDuringPlacement(t *testing.T) {
	f := newFixture(t, store.Pool{Name: "pool", Scope: "my-org", Arch: "amd64", MinRunners: 2, MaxRunners: 2})
	first := f.agent(t, "first", 3)
	other := f.agent(t, "other", 1)
	ctx := t.Context()
	must(t, f.store.PlaceRunner(ctx, store.Runner{Name: "existing", Pool: "pool", AgentID: first.ID}, t0))
	s := f.scaler(&fakeSession{})
	attempts := 0
	s.newName = func() string {
		attempts++
		if attempts == 1 {
			must(t, f.store.SaveOffer(ctx, first.ID, store.Offer{Arch: "amd64", Pools: []string{"pool"}, Slots: 1}, t0))
		} else if attempts > 2 {
			t.Fatal("kept retrying a stale offer")
		}
		return "new"
	}
	must(t, s.Converge(ctx))
	if got := f.runners(t)["new"].AgentID; got != other.ID {
		t.Fatalf("placed on %q, want %q", got, other.ID)
	}
}
