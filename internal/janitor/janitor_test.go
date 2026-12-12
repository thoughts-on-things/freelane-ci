package janitor

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/archives"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
)

var (
	t0   = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	must = storetest.Must
)

type fakeGitHub struct {
	removed   []int64
	scaleSets []int64
}

func (f *fakeGitHub) DeleteScaleSet(_ context.Context, _ string, id int64) error {
	f.scaleSets = append(f.scaleSets, id)
	return nil
}

func (f *fakeGitHub) JITConfig(context.Context, string, int64, string) (string, int64, error) {
	return "", 0, nil
}
func (f *fakeGitHub) RemoveRunner(_ context.Context, _ string, id int64) error {
	f.removed = append(f.removed, id)
	return nil
}

type fakeBucket struct{ deleted []string }

func (f *fakeBucket) Presign(string, string, time.Duration) (string, error) { return "", nil }
func (f *fakeBucket) Delete(_ context.Context, key string) error {
	f.deleted = append(f.deleted, key)
	return nil
}

func TestSweep(t *testing.T) {
	s := storetest.New(t)
	ctx := t.Context()
	now := t0.Add(30 * 24 * time.Hour)

	must(t, s.SyncPools(ctx, []store.Pool{{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 1}}, nil))
	must(t, s.CreateEnrollmentToken(ctx, []byte("t"), "box", "octocat", now))
	agent, err := s.Enroll(ctx, []byte("t"), []byte("c"), "", t0)
	must(t, err)
	must(t, s.SaveOffer(ctx, agent.ID, store.Offer{Arch: "amd64", Slots: 1, Pools: []string{"pool"}}, t0))
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "pool-a", Pool: "pool", AgentID: agent.ID}, t0))
	claimed, err := s.ClaimPending(ctx, agent.ID, t0)
	must(t, err)
	must(t, s.RegisterRunner(ctx, claimed[0], 3, t0))

	must(t, s.RecordJob(ctx, store.Job{ID: 1, Pool: "pool", FinishedAt: now.Add(-100 * 24 * time.Hour), Result: "succeeded"}, now))
	must(t, s.RecordJob(ctx, store.Job{ID: 2, Pool: "pool", FinishedAt: now.Add(-time.Hour), Result: "succeeded"}, now))
	must(t, s.RecordJob(ctx, store.Job{ID: 3, Pool: "pool", QueuedAt: now.Add(-25 * time.Hour)}, now))
	entry := store.CacheEntry{Repository: "my-org/app", JobID: 2, Scope: "main", Key: "k", Version: "v", SizeBytes: 1}
	stale, err := s.ReserveCache(ctx, entry, now.Add(-8*24*time.Hour))
	must(t, err)
	must(t, s.CommitCache(ctx, stale, entry, now.Add(-8*24*time.Hour)))
	must(t, s.SetScaleSetID(ctx, "pool", 11))
	must(t, s.SyncPools(ctx, []store.Pool{{Name: "pool", Scope: "other-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 1}}, nil))

	gh, bucket := &fakeGitHub{}, &fakeBucket{}
	at := now.Add(-6 * time.Minute)
	j := New(Config{JobRetention: 90 * 24 * time.Hour, Archives: archives.New(bucket, "p/", 1<<30), CacheMaxSize: 1 << 30},
		s, gh, "me", func() time.Time { return at }, slog.New(slog.DiscardHandler))
	// Upkeep runs every minute; the agent has been silent all along.
	for ; !at.After(now); at = at.Add(Every) {
		must(t, j.Sweep(ctx))
	}

	if runners, _ := s.ListRunners(ctx); len(runners) != 0 || !slices.Equal(gh.removed, []int64{3}) {
		t.Fatalf("runners = %v, deregistered %v; want the offline agent's runner gone", runners, gh.removed)
	}
	if jobs, _ := s.ListJobs(ctx, store.JobFilter{Limit: 10}); len(jobs) != 2 || jobs[0].ID != 3 || jobs[0].Result != "expired" || jobs[1].ID != 2 {
		t.Fatalf("jobs = %+v, want the old one deleted and the day-old unstarted one expired", jobs)
	}
	if !slices.Equal(gh.scaleSets, []int64{11}) {
		t.Fatalf("deleted scale sets %v, want the one the pool left behind", gh.scaleSets)
	}
	if retired, _ := s.RetiredScaleSets(ctx); len(retired) != 0 {
		t.Fatalf("retired = %v, want none left", retired)
	}
	if !slices.Equal(bucket.deleted, []string{"p/archives/1"}) {
		t.Fatalf("deleted %v, want the stale archive", bucket.deleted)
	}
}

// A restarted control plane sees every agent silent since before it went
// down. Its first sweeps must not forget their runners, or the agents'
// next reports would remove containers running jobs.
func TestSweepAfterAnOutageKeepsRunners(t *testing.T) {
	s := storetest.New(t)
	ctx := t.Context()
	must(t, s.SyncPools(ctx, []store.Pool{{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 1}}, nil))
	must(t, s.CreateEnrollmentToken(ctx, []byte("t"), "box", "octocat", t0.Add(time.Hour)))
	agent, err := s.Enroll(ctx, []byte("t"), []byte("c"), "", t0)
	must(t, err)
	must(t, s.SaveOffer(ctx, agent.ID, store.Offer{Arch: "amd64", Slots: 1, Pools: []string{"pool"}}, t0))
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "pool-a", Pool: "pool", AgentID: agent.ID}, t0))

	at := t0
	j := New(Config{JobRetention: time.Hour}, s, &fakeGitHub{}, "me", func() time.Time { return at }, slog.New(slog.DiscardHandler))
	must(t, j.Sweep(ctx))
	// Down for an hour; the agent reconnects within a minute of the restart.
	for at = t0.Add(time.Hour); at.Before(t0.Add(time.Hour + 2*time.Minute)); at = at.Add(Every) {
		must(t, j.Sweep(ctx))
	}
	if runners, _ := s.ListRunners(ctx); len(runners) != 1 {
		t.Fatalf("runners = %v after the outage, want the runner kept", runners)
	}
}
