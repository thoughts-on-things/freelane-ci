package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
)

var must = storetest.Must

func pool(name string) store.Pool {
	return store.Pool{Name: name, Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "runner:1", MinRunners: 0, MaxRunners: 2}
}

// enroll creates an agent with slots slots serving pools.
func enroll(t *testing.T, s *store.Store, name string, slots int, pools ...string) store.Agent {
	t.Helper()
	must(t, s.CreateEnrollmentToken(ctx, []byte("token-"+name), name, "octocat", t0.Add(time.Hour)))
	agent, err := s.Enroll(ctx, []byte("token-"+name), []byte("credential-"+name), "", t0)
	must(t, err)
	must(t, s.SaveOffer(ctx, agent.ID, store.Offer{Arch: "amd64", Slots: slots, Pools: pools}, t0))
	return agent
}

func TestOpenIsIdempotent(t *testing.T) {
	_, url := storetest.NewWithURL(t)
	again, err := store.Open(ctx, url)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	again.Close()
}

func TestSyncPools(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a"), pool("b")}, nil))
	must(t, s.SetScaleSetID(ctx, "a", 7))
	must(t, s.SetScaleSetID(ctx, "b", 8))

	changed := pool("b")
	changed.Scope = "other-org"
	changed.MaxRunners = 5
	must(t, s.SyncPools(ctx, []store.Pool{pool("a"), changed}, nil))

	pools, err := s.ListPools(ctx)
	must(t, err)
	if len(pools) != 2 || pools[0].ScaleSetID != 7 || pools[1].ScaleSetID != 0 || pools[1].MaxRunners != 5 {
		t.Fatalf("pools = %+v, want a to keep its scale set and b to lose it with its new scope", pools)
	}

	must(t, s.SetScaleSetID(ctx, "b", 9))
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	if _, err := s.GetPool(ctx, "b"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetPool(b) after removal: %v, want ErrNotFound", err)
	}
	retired, err := s.RetiredScaleSets(ctx)
	must(t, err)
	want := []store.RetiredScaleSet{{ID: 8, Scope: "my-org"}, {ID: 9, Scope: "other-org"}}
	if !slices.Equal(retired, want) {
		t.Fatalf("retired = %+v, want b's old scale set and the one of the removed pool", retired)
	}
	// A pool moved back finds its old scale set again, which must then stay.
	must(t, s.SyncPools(ctx, []store.Pool{pool("a"), pool("b")}, nil))
	must(t, s.SetScaleSetID(ctx, "b", 8))
	must(t, s.ForgetRetiredScaleSet(ctx, 9))
	if retired, _ := s.RetiredScaleSets(ctx); len(retired) != 0 {
		t.Fatalf("retired = %+v, want none once 8 is in use again", retired)
	}
}

func TestStartBackoff(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	agent := enroll(t, s, "box", 1, "a")
	fail := func() time.Time {
		t.Helper()
		must(t, s.PlaceRunner(ctx, store.Runner{Name: "runner", Pool: "a", AgentID: agent.ID}, t0))
		claimed, err := s.ClaimPending(ctx, agent.ID, t0)
		must(t, err)
		retry, err := s.StartFailed(ctx, claimed[0], t0)
		must(t, err)
		return retry
	}
	var waits []time.Duration
	for range 4 {
		waits = append(waits, fail().Sub(t0))
	}
	if !slices.Equal(waits, []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second}) {
		t.Fatalf("waits = %v, want doubling from 5s", waits)
	}
	p, err := s.GetPool(ctx, "a")
	must(t, err)
	if !p.StartRetryAt.Equal(t0.Add(40 * time.Second)) {
		t.Fatalf("StartRetryAt = %v", p.StartRetryAt)
	}
	must(t, s.StartSucceeded(ctx, "a"))
	if p, _ = s.GetPool(ctx, "a"); !p.StartRetryAt.IsZero() {
		t.Fatalf("StartRetryAt after a success = %v, want zero", p.StartRetryAt)
	}
	if retry := fail(); !retry.Equal(t0.Add(5 * time.Second)) {
		t.Fatalf("first failure after a success waits %v, want 5s again", retry.Sub(t0))
	}
}

func TestLeases(t *testing.T) {
	s := storetest.New(t)
	got, err := s.AcquireLease(ctx, "pool:a", "one", time.Minute)
	must(t, err)
	if !got {
		t.Fatal("first holder did not get a free lease")
	}
	if got, _ := s.AcquireLease(ctx, "pool:a", "two", time.Minute); got {
		t.Fatal("second holder took a held lease")
	}
	if got, _ := s.AcquireLease(ctx, "pool:a", "one", time.Minute); !got {
		t.Fatal("holder could not renew its lease")
	}
	held, err := s.HeldLeases(ctx)
	must(t, err)
	if !held["pool:a"] {
		t.Fatalf("HeldLeases = %v, want pool:a", held)
	}
	must(t, s.ReleaseLease(ctx, "pool:a", "one"))
	if got, _ := s.AcquireLease(ctx, "pool:a", "two", -time.Second); !got {
		t.Fatal("released lease was not free")
	}
	if got, _ := s.AcquireLease(ctx, "pool:a", "one", time.Minute); !got {
		t.Fatal("expired lease was not free")
	}
}

func TestEnrollment(t *testing.T) {
	s := storetest.New(t)
	must(t, s.CreateEnrollmentToken(ctx, []byte("lost"), "box", "octocat", t0.Add(time.Hour)))
	must(t, s.CreateEnrollmentToken(ctx, []byte("t"), "box", "octocat", t0.Add(time.Hour)))
	if _, err := s.Enroll(ctx, []byte("lost"), []byte("c"), "", t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Enroll with a replaced token: %v, want ErrNotFound", err)
	}
	if _, err := s.Enroll(ctx, []byte("t"), []byte("c"), "", t0.Add(2*time.Hour)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Enroll with an expired token: %v, want ErrNotFound", err)
	}
	agent, err := s.Enroll(ctx, []byte("t"), []byte("c"), "", t0)
	must(t, err)
	if agent.Name != "box" {
		t.Fatalf("agent name = %q, want box", agent.Name)
	}
	if _, err := s.Enroll(ctx, []byte("t"), []byte("c2"), "", t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second Enroll with the same token: %v, want ErrNotFound", err)
	}
	if err := s.CreateEnrollmentToken(ctx, []byte("t2"), "box", "octocat", t0.Add(time.Hour)); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("token for a taken name: %v, want ErrConflict", err)
	}
	found, err := s.AgentByCredential(ctx, []byte("c"))
	must(t, err)
	if found.ID != agent.ID {
		t.Fatalf("AgentByCredential = %s, want %s", found.ID, agent.ID)
	}
	if _, err := s.AgentByCredential(ctx, []byte("nope")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown credential: %v, want ErrNotFound", err)
	}
}

func TestPlaceRunnerRespectsSlots(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a"), pool("b")}, nil))
	agent := enroll(t, s, "box", 2, "a", "b")

	must(t, s.PlaceRunner(ctx, store.Runner{Name: "a-1", Pool: "a", AgentID: agent.ID}, t0))
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "b-1", Pool: "b", AgentID: agent.ID}, t0))
	if err := s.PlaceRunner(ctx, store.Runner{Name: "a-2", Pool: "a", AgentID: agent.ID}, t0); !errors.Is(err, store.ErrNoRoom) {
		t.Fatalf("third runner on a two-slot agent: %v, want ErrNoRoom", err)
	}
	runners, err := s.ListRunners(ctx)
	must(t, err)
	if used := store.CountRunners(runners); used.Agent(agent.ID) != 2 || used[agent.ID]["a"] != 1 {
		t.Fatalf("usage = %v, want 2 on the agent, 1 in a", used)
	}
}

func TestClaimPendingOnce(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	agent := enroll(t, s, "box", 2, "a")
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "a-1", Pool: "a", AgentID: agent.ID}, t0))

	first, err := s.ClaimPending(ctx, agent.ID, t0)
	must(t, err)
	second, err := s.ClaimPending(ctx, agent.ID, t0)
	must(t, err)
	if len(first) != 1 || first[0].State != store.RunnerStarting || len(second) != 0 {
		t.Fatalf("claims = %v then %v, want the runner once", first, second)
	}
}

func TestReconcile(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	agent := enroll(t, s, "box", 6, "a")
	for _, name := range []string{"started", "late", "slow", "idle", "leaving"} {
		must(t, s.PlaceRunner(ctx, store.Runner{Name: name, Pool: "a", AgentID: agent.ID}, t0))
	}
	// Everything but "pending" was sent to the agent; "slow" long ago.
	_, err := s.ClaimPending(ctx, agent.ID, t0)
	must(t, err)
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "pending", Pool: "a", AgentID: agent.ID}, t0))
	if _, err := s.Reconcile(ctx, agent.ID, store.Report{Containers: []string{"idle", "leaving"}}, t0, time.Minute, time.Hour); err != nil {
		t.Fatal(err)
	}
	moved, err := s.MarkRemoving(ctx, "leaving", store.RunnerIdle, t0)
	must(t, err)
	if !moved {
		t.Fatal("MarkRemoving did not move an idle runner")
	}

	got, err := s.Reconcile(ctx, agent.ID, store.Report{Containers: []string{"started", "idle", "leaving", "stranger"}}, t0.Add(10*time.Minute), time.Minute, 5*time.Minute)
	must(t, err)
	slices.Sort(got.Remove)
	if !slices.Equal(got.Remove, []string{"leaving", "stranger"}) {
		t.Errorf("Remove = %v, want the removing runner and the unknown container", got.Remove)
	}
	var gone []string
	for _, r := range got.Gone {
		gone = append(gone, r.Name)
	}
	slices.Sort(gone)
	if !slices.Equal(gone, []string{"late", "slow"}) {
		t.Errorf("Gone = %v, want the starting runners that never appeared", gone)
	}
	runners, err := s.PoolRunners(ctx, "a")
	must(t, err)
	states := map[string]store.RunnerState{}
	for _, r := range runners {
		states[r.Name] = r.State
	}
	want := map[string]store.RunnerState{"started": store.RunnerIdle, "idle": store.RunnerIdle, "leaving": store.RunnerRemoving, "pending": store.RunnerPending}
	if len(states) != len(want) {
		t.Fatalf("states = %v, want %v", states, want)
	}
	for name, state := range want {
		if states[name] != state {
			t.Errorf("%s is %s, want %s", name, states[name], state)
		}
	}

	got, err = s.Reconcile(ctx, agent.ID, store.Report{Containers: []string{"started", "idle"}}, t0.Add(11*time.Minute), time.Minute, 5*time.Minute)
	must(t, err)
	if len(got.Remove) != 0 || len(got.Gone) != 1 || got.Gone[0].Name != "leaving" {
		t.Fatalf("after removal: %+v, want only leaving gone", got)
	}
}

func TestReconcileForgetsFailedStartsAtOnce(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	agent := enroll(t, s, "box", 2, "a")
	for _, name := range []string{"broken", "pulling"} {
		must(t, s.PlaceRunner(ctx, store.Runner{Name: name, Pool: "a", AgentID: agent.ID}, t0))
	}
	_, err := s.ClaimPending(ctx, agent.ID, t0)
	must(t, err)
	got, err := s.Reconcile(ctx, agent.ID, store.Report{Failed: []string{"broken"}}, t0.Add(time.Second), time.Minute, time.Hour)
	must(t, err)
	if len(got.Gone) != 1 || got.Gone[0].Name != "broken" {
		t.Fatalf("Gone = %+v, want only the failed start", got.Gone)
	}
}

// A start command lost on the wire must not hold its slot until the start
// timeout: once reports stop mentioning the runner past the grace period, it
// is freed. A runner the agent says it is still starting stays.
func TestReconcileFreesLostStarts(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	agent := enroll(t, s, "box", 2, "a")
	for _, name := range []string{"lost", "pulling"} {
		must(t, s.PlaceRunner(ctx, store.Runner{Name: name, Pool: "a", AgentID: agent.ID}, t0))
	}
	_, err := s.ClaimPending(ctx, agent.ID, t0)
	must(t, err)
	report := store.Report{Starting: []string{"pulling"}}

	got, err := s.Reconcile(ctx, agent.ID, report, t0.Add(10*time.Second), 30*time.Second, 10*time.Minute)
	must(t, err)
	if len(got.Gone) != 0 {
		t.Fatalf("within grace: Gone = %+v, want none: the report may have crossed the command", got.Gone)
	}
	got, err = s.Reconcile(ctx, agent.ID, report, t0.Add(31*time.Second), 30*time.Second, 10*time.Minute)
	must(t, err)
	if len(got.Gone) != 1 || got.Gone[0].Name != "lost" {
		t.Fatalf("after grace: Gone = %+v, want only the runner the agent never mentioned", got.Gone)
	}
	got, err = s.Reconcile(ctx, agent.ID, report, t0.Add(11*time.Minute), 30*time.Second, 10*time.Minute)
	must(t, err)
	if len(got.Gone) != 1 || got.Gone[0].Name != "pulling" {
		t.Fatalf("after the start timeout: Gone = %+v, want the stuck start", got.Gone)
	}
}

// When a runner's container is gone, its job can't still be running. If
// GitHub's JobCompleted message was lost, the job is closed anyway, so it
// doesn't hold a pool slot forever. A late result still lands.
func TestGoneRunnersCloseTheirJobs(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	agent := enroll(t, s, "box", 1, "a")
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "r", Pool: "a", AgentID: agent.ID}, t0))
	_, err := s.ClaimPending(ctx, agent.ID, t0)
	must(t, err)
	_, err = s.Reconcile(ctx, agent.ID, store.Report{Containers: []string{"r"}}, t0, time.Minute, time.Hour)
	must(t, err)
	must(t, s.RecordJob(ctx, store.Job{ID: 7, Pool: "a", Runner: "r", QueuedAt: t0, StartedAt: t0}, t0))

	got, err := s.Reconcile(ctx, agent.ID, store.Report{}, t0.Add(time.Hour), time.Minute, time.Hour)
	must(t, err)
	if len(got.Gone) != 1 {
		t.Fatalf("Gone = %+v, want the exited runner", got.Gone)
	}
	job, err := s.GetJob(ctx, 7)
	must(t, err)
	if job.Result != "unknown" || !job.FinishedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("job = %+v, want it closed as unknown", job)
	}
	must(t, s.RecordJob(ctx, store.Job{ID: 7, Pool: "a", Runner: "r", FinishedAt: t0.Add(time.Minute), Result: "succeeded"}, t0))
	if job, _ = s.GetJob(ctx, 7); job.Result != "succeeded" {
		t.Fatalf("late result: %q, want succeeded", job.Result)
	}
}

func TestExpireUnstartedJobs(t *testing.T) {
	s := storetest.New(t)
	must(t, s.RecordJob(ctx, store.Job{ID: 1, Pool: "a", QueuedAt: t0}, t0))
	must(t, s.RecordJob(ctx, store.Job{ID: 2, Pool: "a", QueuedAt: t0.Add(2 * time.Hour)}, t0))
	must(t, s.RecordJob(ctx, store.Job{ID: 3, Pool: "a", QueuedAt: t0, Runner: "r", StartedAt: t0}, t0))
	must(t, s.ExpireUnstartedJobs(ctx, t0.Add(time.Hour), t0.Add(25*time.Hour)))
	for id, want := range map[int64]string{1: "expired", 2: "", 3: ""} {
		if job, _ := s.GetJob(ctx, id); job.Result != want {
			t.Errorf("job %d result %q, want %q", id, job.Result, want)
		}
	}
}

func TestRecordJobMovesItsRunner(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	agent := enroll(t, s, "box", 1, "a")
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "r", Pool: "a", AgentID: agent.ID}, t0))
	_, err := s.ClaimPending(ctx, agent.ID, t0)
	must(t, err)

	base := store.Job{ID: 42, Pool: "a", Repository: "my-org/app", Workflow: "ci.yml", Name: "test", RunID: 9, GitHubJobID: "job-guid", Event: "push"}
	queued := base
	queued.QueuedAt, queued.AssignedAt = t0, t0.Add(time.Second)
	must(t, s.RecordJob(ctx, queued, t0))
	started := base
	started.Runner, started.StartedAt = "r", t0.Add(time.Minute)
	must(t, s.RecordJob(ctx, started, t0))

	job, err := s.RunnerJob(ctx, agent.ID, "r")
	must(t, err)
	if job.ID != 42 || job.Repository != "my-org/app" || job.GitHubJobID != "job-guid" {
		t.Fatalf("RunnerJob = %+v, want job 42", job)
	}
	if _, err := s.RunnerJob(ctx, "00000000-0000-0000-0000-000000000000", "r"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("RunnerJob from another agent: %v, want ErrNotFound", err)
	}

	finished := base
	finished.Runner, finished.FinishedAt, finished.Result = "r", t0.Add(2*time.Minute), "succeeded"
	must(t, s.RecordJob(ctx, finished, t0))
	// A late, repeated message must not undo what is known.
	must(t, s.RecordJob(ctx, queued, t0))

	job, err = s.GetJob(ctx, 42)
	must(t, err)
	if job.Runner != "r" || job.AgentID != agent.ID || !job.QueuedAt.Equal(t0) || !job.StartedAt.Equal(t0.Add(time.Minute)) || job.Result != "succeeded" {
		t.Fatalf("job = %+v", job)
	}
	removing, err := s.RemovingRunners(ctx, agent.ID)
	must(t, err)
	if !slices.Equal(removing, []string{"r"}) {
		t.Fatalf("RemovingRunners = %v, want the finished runner", removing)
	}
}

func TestListJobsActiveSince(t *testing.T) {
	s := storetest.New(t)
	finished := func(id int64, at time.Time) {
		must(t, s.RecordJob(ctx, store.Job{ID: id, Pool: "a", Repository: "my-org/app", QueuedAt: t0}, t0))
		must(t, s.RecordJob(ctx, store.Job{ID: id, FinishedAt: at, Result: "succeeded"}, at))
	}
	finished(1, t0.Add(time.Minute))
	finished(2, t0.Add(10*time.Minute))
	must(t, s.RecordJob(ctx, store.Job{ID: 3, Pool: "a", Repository: "my-org/app", QueuedAt: t0}, t0))

	jobs, err := s.ListJobs(ctx, store.JobFilter{ActiveSince: t0.Add(5 * time.Minute), Limit: 10})
	must(t, err)
	if ids(jobs) != "3,2" {
		t.Fatalf("active since = %s, want the unfinished job and the one finished after", ids(jobs))
	}
}

func TestListJobsPages(t *testing.T) {
	s := storetest.New(t)
	for id := int64(1); id <= 5; id++ {
		repo := "my-org/app"
		if id%2 == 0 {
			repo = "my-org/site"
		}
		must(t, s.RecordJob(ctx, store.Job{ID: id, Pool: "a", Repository: repo, QueuedAt: t0}, t0))
	}
	page, err := s.ListJobs(ctx, store.JobFilter{Limit: 2})
	must(t, err)
	next, err := s.ListJobs(ctx, store.JobFilter{Limit: 2, BeforeID: page[1].ID})
	must(t, err)
	if ids(page) != "5,4" || ids(next) != "3,2" {
		t.Fatalf("pages = %s then %s, want 5,4 then 3,2", ids(page), ids(next))
	}
	site, err := s.ListJobs(ctx, store.JobFilter{Repository: "my-org/site", Limit: 10})
	must(t, err)
	if ids(site) != "4,2" {
		t.Fatalf("filtered = %s, want 4,2", ids(site))
	}

	must(t, s.RecordJob(ctx, store.Job{ID: 1, FinishedAt: t0.Add(time.Minute), Result: "failed"}, t0))
	live, err := s.LiveJobs(ctx, 10)
	must(t, err)
	if ids(live) != "5,4,3,2,1" {
		t.Fatalf("live = %s, want unfinished jobs then the finished one", ids(live))
	}
}

func ids(jobs []store.Job) string {
	var out []byte
	for i, j := range jobs {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, byte('0'+j.ID))
	}
	return string(out)
}

func TestLookupCacheMatchesLikeGitHub(t *testing.T) {
	s := storetest.New(t)
	save := func(scope, key string, at time.Time) {
		t.Helper()
		entry := store.CacheEntry{Repository: "my-org/app", JobID: 1, Scope: scope, Key: key, Version: "v", SizeBytes: 10}
		id, err := s.ReserveCache(ctx, entry, at)
		must(t, err)
		must(t, s.CommitCache(ctx, id, entry, at))
	}
	save("refs/heads/main", "deps-old", t0)
	save("refs/heads/main", "deps-new", t0.Add(time.Minute))
	save("refs/heads/feature", "deps-feature", t0)

	cases := []struct {
		name        string
		scopes      []string
		key         string
		restoreKeys []string
		want        string
	}{
		{"exact", []string{"refs/heads/main"}, "deps-old", nil, "deps-old"},
		{"newest prefix", []string{"refs/heads/main"}, "deps-", nil, "deps-new"},
		{"restore key", []string{"refs/heads/main"}, "nothing", []string{"deps-o"}, "deps-old"},
		{"own scope first", []string{"refs/heads/feature", "refs/heads/main"}, "deps-", nil, "deps-feature"},
		{"falls back to base scope", []string{"refs/heads/other", "refs/heads/main"}, "deps-new", nil, "deps-new"},
		{"other repository's scope unreadable", []string{"refs/heads/other"}, "deps-", nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, err := s.LookupCache(ctx, "my-org/app", c.scopes, c.key, c.restoreKeys, "v", t0)
			if c.want == "" {
				if !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("got %+v, %v; want ErrNotFound", e, err)
				}
				return
			}
			must(t, err)
			if e.Key != c.want {
				t.Fatalf("matched %q, want %q", e.Key, c.want)
			}
		})
	}
	if _, err := s.LookupCache(ctx, "my-org/other", []string{"refs/heads/main"}, "deps-old", nil, "v", t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("another repository found the cache: %v", err)
	}
}

func TestReserveAndCommitCache(t *testing.T) {
	s := storetest.New(t)
	must(t, s.RecordJob(ctx, store.Job{ID: 1, Pool: "a", QueuedAt: t0}, t0))
	entry := store.CacheEntry{Repository: "my-org/app", JobID: 1, Scope: "refs/heads/main", Key: "k", Version: "v", SizeBytes: 5}
	id, err := s.ReserveCache(ctx, entry, t0)
	must(t, err)
	other := entry
	other.JobID = 2
	if _, err := s.ReserveCache(ctx, other, t0); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("reservation while job 1 runs: %v, want ErrConflict", err)
	}
	if _, err := s.LookupCache(ctx, entry.Repository, []string{entry.Scope}, "k", nil, "v", t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("uncommitted upload was restorable: %v", err)
	}
	wrongScope := entry
	wrongScope.Scope = "refs/heads/other"
	if err := s.CommitCache(ctx, id, wrongScope, t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("commit from another scope: %v, want ErrNotFound", err)
	}
	if err := s.CommitCache(ctx, id, other, t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("commit from another job: %v, want ErrNotFound", err)
	}
	must(t, s.CommitCache(ctx, id, entry, t0))
	if err := s.CommitCache(ctx, id, entry, t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second commit: %v, want ErrNotFound", err)
	}
}

// A canceled save leaves an unfinished reservation. Once its job has ended,
// the next job takes the key over under the same ID instead of waiting hours
// for it to expire.
func TestReserveCacheTakesOverAnEndedJobsUpload(t *testing.T) {
	s := storetest.New(t)
	must(t, s.RecordJob(ctx, store.Job{ID: 1, Pool: "a", QueuedAt: t0}, t0))
	entry := store.CacheEntry{Repository: "my-org/app", JobID: 1, Scope: "refs/heads/main", Key: "k", Version: "v"}
	id, err := s.ReserveCache(ctx, entry, t0)
	must(t, err)
	must(t, s.RecordJob(ctx, store.Job{ID: 1, Pool: "a", FinishedAt: t0.Add(time.Minute), Result: "canceled"}, t0))

	next := entry
	next.JobID = 2
	got, err := s.ReserveCache(ctx, next, t0.Add(2*time.Minute))
	must(t, err)
	if got != id {
		t.Fatalf("took over as %d, want the same ID %d so its archive is overwritten", got, id)
	}
	next.SizeBytes = 3
	must(t, s.CommitCache(ctx, id, next, t0.Add(3*time.Minute)))
	if _, err := s.ReserveCache(ctx, entry, t0.Add(4*time.Minute)); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("reserving a committed key: %v, want ErrConflict", err)
	}
}

func TestCacheToEvict(t *testing.T) {
	s := storetest.New(t)
	save := func(key string, size int64, used time.Time, commit bool) {
		t.Helper()
		entry := store.CacheEntry{Repository: "my-org/app", JobID: 1, Scope: "main", Key: key, Version: "v", SizeBytes: size}
		id, err := s.ReserveCache(ctx, entry, used)
		must(t, err)
		if commit {
			must(t, s.CommitCache(ctx, id, entry, used))
		}
	}
	now := t0.Add(30 * 24 * time.Hour)
	save("stale", 1, now.Add(-8*24*time.Hour), true)
	save("abandoned", 0, now.Add(-7*time.Hour), false)
	save("uploading", 0, now.Add(-time.Hour), false)
	save("oldest-fresh", 40, now.Add(-3*time.Hour), true)
	save("recent", 40, now.Add(-2*time.Hour), true)
	save("newest", 40, now.Add(-time.Hour), true)

	evict, err := s.CacheToEvict(ctx, now, 6*time.Hour, 7*24*time.Hour, 100)
	must(t, err)
	var keys []string
	for _, e := range evict {
		keys = append(keys, e.Key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"abandoned", "oldest-fresh", "stale"}) {
		t.Fatalf("evict = %v, want the abandoned upload, the stale cache and the least recently used over 100 bytes", keys)
	}
}

func TestForgetOfflineRunners(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	away := enroll(t, s, "away", 1, "a")
	here := enroll(t, s, "here", 1, "a")
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "lost", Pool: "a", AgentID: away.ID}, t0))
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "kept", Pool: "a", AgentID: here.ID}, t0))
	must(t, s.TouchAgent(ctx, here.ID, "", t0.Add(10*time.Minute), time.Minute))

	// Up since t0: "away" has been silent for ten minutes of it.
	gone, err := s.ForgetOfflineRunners(ctx, t0.Add(10*time.Minute), t0, 5*time.Minute)
	must(t, err)
	if len(gone) != 1 || gone[0].Name != "lost" {
		t.Fatalf("gone = %+v, want the offline agent's runner", gone)
	}
}

// After an outage of the control plane or its database, every agent looks
// silent. Only silence since the control plane came back counts, or the first
// upkeep would forget every runner and the next reports would remove them.
func TestForgetOfflineRunnersIgnoresAnOutage(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	agent := enroll(t, s, "box", 1, "a")
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "busy", Pool: "a", AgentID: agent.ID}, t0))
	must(t, s.TouchAgent(ctx, agent.ID, "", t0, time.Minute))

	if _, err := s.Heartbeat(ctx, t0, 2*time.Minute); err != nil {
		t.Fatal(err)
	}
	// Down for an hour, then back.
	back := t0.Add(time.Hour)
	upSince, err := s.Heartbeat(ctx, back, 2*time.Minute)
	if err != nil || !upSince.Equal(back) {
		t.Fatalf("Heartbeat after the outage = %v, %v; want up since %v", upSince, err, back)
	}
	gone, err := s.ForgetOfflineRunners(ctx, back, upSince, 5*time.Minute)
	must(t, err)
	if len(gone) != 0 {
		t.Fatalf("gone = %+v right after the outage, want none", gone)
	}
	// Upkeep runs every minute; the agent stays silent past the limit.
	for at := back.Add(time.Minute); !at.After(back.Add(6 * time.Minute)); at = at.Add(time.Minute) {
		if upSince, err = s.Heartbeat(ctx, at, 2*time.Minute); err != nil || !upSince.Equal(back) {
			t.Fatalf("Heartbeat at %v = %v, %v; want still up since %v", at, upSince, err, back)
		}
	}
	gone, err = s.ForgetOfflineRunners(ctx, back.Add(6*time.Minute), upSince, 5*time.Minute)
	must(t, err)
	if len(gone) != 1 {
		t.Fatalf("gone = %+v, want the runner once the agent stayed silent while the control plane was up", gone)
	}
}

func TestDeleteAgentReturnsItsRunners(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	agent := enroll(t, s, "box", 1, "a")
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "r", Pool: "a", AgentID: agent.ID}, t0))
	name, runners, err := s.DeleteAgent(ctx, agent.ID, t0)
	must(t, err)
	if name != "box" || len(runners) != 1 {
		t.Fatalf("deleted %q with runners %v, want box and its one runner", name, runners)
	}
	if _, _, err := s.DeleteAgent(ctx, agent.ID, t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second delete: %v, want ErrNotFound", err)
	}
}

func TestNotifications(t *testing.T) {
	s := storetest.New(t)
	listenCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	fleet, stop := s.SubscribeFleet()
	defer stop()
	go s.Listen(listenCtx, func(err error) { t.Errorf("listen: %v", err) })
	// The first signal comes once the listener is connected.
	wait(t, fleet)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	wait(t, fleet)

	agent := enroll(t, s, "box", 1, "a")
	work, stopAgent := s.SubscribeAgent(agent.ID)
	defer stopAgent()
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "r", Pool: "a", AgentID: agent.ID}, t0))
	wait(t, work)
}

func wait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("no notification")
	}
}

func TestSessions(t *testing.T) {
	s := storetest.New(t)
	must(t, s.CreateSession(ctx, []byte("a"), store.Session{Login: "octocat", CheckedAt: t0}, t0.Add(time.Hour)))
	must(t, s.CreateSession(ctx, []byte("b"), store.Session{Login: "mona", Admin: true, CheckedAt: t0}, t0.Add(time.Hour)))
	must(t, s.RecheckedSession(ctx, []byte("a"), true, t0.Add(time.Minute)))
	got, err := s.GetSession(ctx, []byte("a"), t0)
	must(t, err)
	if want := (store.Session{Login: "octocat", Admin: true, CheckedAt: t0.Add(time.Minute)}); got.Login != want.Login || got.Admin != want.Admin || !got.CheckedAt.Equal(want.CheckedAt) {
		t.Fatalf("session = %+v, want %+v", got, want)
	}
	if _, err := s.GetSession(ctx, []byte("a"), t0.Add(time.Hour)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired session: %v, want ErrNotFound", err)
	}
	ended, err := s.DeleteSessions(ctx)
	if err != nil || ended != 2 {
		t.Fatalf("DeleteSessions = %d, %v; want both", ended, err)
	}
}

func TestExpireDropsOldAuditEvents(t *testing.T) {
	s := storetest.New(t)
	must(t, s.AddAuditEvent(ctx, store.AuditEvent{At: t0, Actor: "octocat", Action: store.AuditSignedIn}))
	must(t, s.AddAuditEvent(ctx, store.AuditEvent{At: t0.Add(48 * time.Hour), Actor: "mona", Action: store.AuditSignedIn, IP: "192.0.2.1"}))
	must(t, s.Expire(ctx, t0.Add(48*time.Hour), t0.Add(24*time.Hour)))
	events, err := s.ListAuditEvents(ctx, 0, 10)
	must(t, err)
	if len(events) != 1 || events[0].Actor != "mona" || events[0].IP != "192.0.2.1" {
		t.Fatalf("events = %+v, want only the recent one", events)
	}
}

func TestPlaceRunnerChecksCurrentOffer(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a"), pool("b")}, nil))
	a := enroll(t, s, "box", 3, "a")
	for _, tc := range []struct {
		name, arch, pool string
		age              time.Duration
	}{
		{"dropped pool", "amd64", "b", 0},
		{"wrong architecture", "arm64", "a", 0},
		{"offline", "amd64", "a", store.OfflineAfter},
	} {
		must(t, s.SaveOffer(ctx, a.ID, store.Offer{Arch: tc.arch, Slots: 3, Pools: []string{tc.pool}}, t0))
		err := s.PlaceRunner(ctx, store.Runner{Name: tc.name, Pool: "a", AgentID: a.ID}, t0.Add(tc.age))
		if !errors.Is(err, store.ErrNoRoom) {
			t.Errorf("%s: got %v, want ErrNoRoom", tc.name, err)
		}
	}
}

func TestReconcileRemovesEachUnknownContainerOnce(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	agent := enroll(t, s, "box", 1, "a")
	report := store.Report{Containers: []string{"stray", "stray"}}
	got, err := s.Reconcile(ctx, agent.ID, report, t0, time.Minute, time.Hour)
	must(t, err)
	if !slices.Equal(got.Remove, []string{"stray"}) {
		t.Fatalf("Remove = %v, want one removal", got.Remove)
	}
}

func TestChangedOfferReleasesUnregisteredRunners(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a"), pool("b")}, nil))
	a := enroll(t, s, "box", 4, "a", "b")
	place := func(name, pool string) {
		t.Helper()
		must(t, s.PlaceRunner(ctx, store.Runner{Name: name, Pool: pool, AgentID: a.ID}, t0))
	}
	place("registered", "a")
	place("starting", "a")
	claimed, err := s.ClaimPending(ctx, a.ID, t0)
	must(t, err)
	for _, r := range claimed {
		if r.Name == "registered" {
			must(t, s.RegisterRunner(ctx, r, 1, t0))
		}
	}
	place("pending", "a")
	place("kept", "b")
	must(t, s.SaveOffer(ctx, a.ID, store.Offer{Arch: "amd64", Slots: 4, Pools: []string{"b"}}, t0))
	runners, err := s.ListRunners(ctx)
	must(t, err)
	if len(runners) != 2 || runners[0].Name != "kept" || runners[1].Name != "registered" {
		t.Fatalf("runners after dropping a pool = %+v", runners)
	}
	must(t, s.SaveOffer(ctx, a.ID, store.Offer{Arch: "amd64", Slots: 1, Pools: []string{"b"}}, t0))
	runners, err = s.ListRunners(ctx)
	must(t, err)
	if len(runners) != 1 || runners[0].Name != "registered" {
		t.Fatalf("runners after reducing slots = %+v", runners)
	}
}

func TestRegistrationRestartsGraceForDelivery(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, nil))
	a := enroll(t, s, "box", 1, "a")
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "r", Pool: "a", AgentID: a.ID}, t0))
	claimed, err := s.ClaimPending(ctx, a.ID, t0)
	must(t, err)
	must(t, s.RegisterRunner(ctx, claimed[0], 7, t0.Add(25*time.Second)))
	got, err := s.Reconcile(ctx, a.ID, store.Report{}, t0.Add(31*time.Second), 30*time.Second, time.Minute)
	must(t, err)
	if len(got.Gone) != 0 {
		t.Fatalf("freed a runner only six seconds after registration: %v", got.Gone)
	}
	got, err = s.Reconcile(ctx, a.ID, store.Report{}, t0.Add(56*time.Second), 30*time.Second, time.Minute)
	must(t, err)
	if len(got.Gone) != 1 || got.Gone[0].GitHubRunnerID != 7 {
		t.Fatalf("want the lost registration after grace, got %v", got.Gone)
	}
}
