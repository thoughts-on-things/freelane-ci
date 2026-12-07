package fleet

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/actions/scaleset"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
)

var start = time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

// fakeScaler runs whatever runners the test sets and fails when told to.
type fakeScaler struct {
	runners []string
	err     error
}

func (f *fakeScaler) Scale(context.Context, *scaleset.RunnerScaleSetMessage) error { return f.err }
func (f *fakeScaler) Runners() []string                                            { return f.runners }

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestFleet(maxRunners int32) (*Fleet, *fakeScaler, *clock) {
	scaler := &fakeScaler{}
	c := &clock{t: start}
	f := New(scaler, &freelanev1.Pool{Name: "pool", MaxRunners: maxRunners}, c.now)
	return f, scaler, c
}

func base(id int64) scaleset.JobMessageBase {
	return scaleset.JobMessageBase{
		RunnerRequestID: id,
		OwnerName:       "my-org",
		RepositoryName:  "api",
		JobWorkflowRef:  "my-org/api/.github/workflows/ci.yml@refs/heads/main",
		JobDisplayName:  "test",
		WorkflowRunID:   900,
		EventName:       "push",
		QueueTime:       start.Add(-5 * time.Second),
	}
}

func scale(t *testing.T, f *Fleet, msg *scaleset.RunnerScaleSetMessage) {
	t.Helper()
	if err := f.Scale(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
}

func assigned(id int64, at time.Time) *scaleset.RunnerScaleSetMessage {
	b := base(id)
	b.ScaleSetAssignTime = at
	return &scaleset.RunnerScaleSetMessage{
		JobAssignedMessages: []*scaleset.JobAssigned{{JobMessageBase: b}},
		Statistics:          &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 1},
	}
}

func started(id int64, runner string, at time.Time) *scaleset.RunnerScaleSetMessage {
	b := base(id)
	b.RunnerAssignTime = at
	return &scaleset.RunnerScaleSetMessage{
		JobStartedMessages: []*scaleset.JobStarted{{RunnerName: runner, JobMessageBase: b}},
		Statistics:         &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 1, TotalRunningJobs: 1},
	}
}

func completed(id int64, runner, result string, at time.Time) *scaleset.RunnerScaleSetMessage {
	b := base(id)
	b.FinishTime = at
	return &scaleset.RunnerScaleSetMessage{
		JobCompletedMessages: []*scaleset.JobCompleted{{RunnerName: runner, Result: result, JobMessageBase: b}},
		Statistics:           &scaleset.RunnerScaleSetStatistic{},
	}
}

func TestSnapshotFollowsAJobThroughItsLifecycle(t *testing.T) {
	f, scaler, _ := newTestFleet(2)
	scale(t, f, assigned(1, start))
	scaler.runners = []string{"pool-a"}
	scale(t, f, started(1, "pool-a", start.Add(3*time.Second)))
	scale(t, f, completed(1, "pool-a", "succeeded", start.Add(time.Minute)))

	jobs := f.Snapshot().GetJobs()
	if len(jobs) != 1 {
		t.Fatalf("jobs = %d, want 1", len(jobs))
	}
	job := jobs[0]
	if job.GetId() != 1 || job.GetRepository() != "my-org/api" || job.GetWorkflow() != "ci.yml" || job.GetName() != "test" ||
		job.GetRunId() != 900 || job.GetEvent() != "push" || job.GetRunner() != "pool-a" || job.GetResult() != "succeeded" {
		t.Fatalf("job = %v", job)
	}
	if !job.GetQueuedAt().AsTime().Equal(start.Add(-5*time.Second)) || !job.GetAssignedAt().AsTime().Equal(start) ||
		!job.GetStartedAt().AsTime().Equal(start.Add(3*time.Second)) || !job.GetFinishedAt().AsTime().Equal(start.Add(time.Minute)) {
		t.Fatalf("times = %v %v %v %v", job.GetQueuedAt(), job.GetAssignedAt(), job.GetStartedAt(), job.GetFinishedAt())
	}
}

func TestSnapshotUsesTheDaemonClockWhenGitHubSendsNoTime(t *testing.T) {
	f, _, c := newTestFleet(2)
	c.advance(time.Minute)
	scale(t, f, assigned(1, time.Time{}))
	if got := f.Snapshot().GetJobs()[0].GetAssignedAt().AsTime(); !got.Equal(c.t) {
		t.Fatalf("assigned_at = %v, want %v", got, c.t)
	}
}

func TestSnapshotMarksRunnersBusyWithTheirJob(t *testing.T) {
	f, scaler, c := newTestFleet(2)
	scaler.runners = []string{"pool-a", "pool-b"}
	scale(t, f, nil)
	c.advance(time.Minute)
	scale(t, f, started(1, "pool-b", c.t))

	runners := f.Snapshot().GetRunners()
	if len(runners) != 2 {
		t.Fatalf("runners = %v", runners)
	}
	idle, busy := runners[0], runners[1]
	if idle.GetName() != "pool-a" || idle.GetBusy() || idle.GetJobId() != 0 || !idle.GetSince().AsTime().Equal(start) {
		t.Fatalf("idle runner = %v", idle)
	}
	if busy.GetName() != "pool-b" || !busy.GetBusy() || busy.GetJobId() != 1 {
		t.Fatalf("busy runner = %v", busy)
	}
}

func TestSnapshotForgetsRunnersThatAreGone(t *testing.T) {
	f, scaler, _ := newTestFleet(2)
	scaler.runners = []string{"pool-a"}
	scale(t, f, nil)
	scaler.runners = nil
	scale(t, f, nil)
	if got := f.Snapshot().GetRunners(); len(got) != 0 {
		t.Fatalf("runners = %v, want none", got)
	}
}

func TestSnapshotCountsWaitingJobsFromGitHubStatistics(t *testing.T) {
	f, _, _ := newTestFleet(2)
	scale(t, f, &scaleset.RunnerScaleSetMessage{Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 5, TotalRunningJobs: 2}})
	if got := f.Snapshot().GetWaiting(); got != 3 {
		t.Fatalf("waiting = %d, want 3", got)
	}
}

func TestSnapshotListsUnfinishedJobsFirstThenNewestFinished(t *testing.T) {
	f, _, c := newTestFleet(5)
	scale(t, f, assigned(1, c.t))
	scale(t, f, completed(1, "pool-a", "failed", c.t))
	c.advance(time.Minute)
	scale(t, f, assigned(2, c.t))
	scale(t, f, completed(2, "pool-b", "succeeded", c.t))
	scale(t, f, assigned(3, c.t))

	var ids []int64
	for _, job := range f.Snapshot().GetJobs() {
		ids = append(ids, job.GetId())
	}
	if !slices.Equal(ids, []int64{3, 2, 1}) {
		t.Fatalf("job order = %v, want [3 2 1]", ids)
	}
}

func TestSnapshotKeepsOnlyRecentFinishedJobs(t *testing.T) {
	f, _, c := newTestFleet(5)
	for id := int64(1); id <= keepFinished+5; id++ {
		c.advance(time.Second)
		scale(t, f, completed(id, "pool-a", "succeeded", c.t))
	}
	jobs := f.Snapshot().GetJobs()
	if len(jobs) != keepFinished || jobs[len(jobs)-1].GetId() != 6 {
		t.Fatalf("kept %d jobs ending at %d, want %d ending at 6", len(jobs), jobs[len(jobs)-1].GetId(), keepFinished)
	}
}

func TestSnapshotReportsMostRunnersBusyPerMinute(t *testing.T) {
	f, scaler, c := newTestFleet(5)
	scaler.runners = []string{"pool-a", "pool-b"}
	scale(t, f, started(1, "pool-a", c.t))
	scale(t, f, started(2, "pool-b", c.t))
	c.advance(20 * time.Second)
	scale(t, f, completed(2, "pool-b", "succeeded", c.t))
	c.advance(2 * time.Minute) // a quiet minute carries the last count, and a minute counts its busiest moment
	scale(t, f, completed(1, "pool-a", "succeeded", c.t))

	if got := f.Snapshot().GetBusyPerMinute(); !slices.Equal(got, []int32{2, 1, 1}) {
		t.Fatalf("busy per minute = %v, want [2 1 1]", got)
	}
}

func TestSnapshotKeepsTheLastHourOfBusyMinutes(t *testing.T) {
	f, _, c := newTestFleet(5)
	for range 90 {
		scale(t, f, nil)
		c.advance(time.Minute)
	}
	if got := len(f.Snapshot().GetBusyPerMinute()); got != 60 {
		t.Fatalf("minutes = %d, want 60", got)
	}
}

func TestSnapshotProblems(t *testing.T) {
	tests := []struct {
		name     string
		max      int32
		runners  []string
		messages []*scaleset.RunnerScaleSetMessage
		wait     time.Duration
		want     freelanev1.Problem_Kind
		wantJob  int64
	}{
		{
			name: "none while jobs start quickly",
			max:  2, wait: time.Minute,
			messages: []*scaleset.RunnerScaleSetMessage{assigned(1, start)},
		},
		{
			name: "pool full while jobs wait",
			max:  1, runners: []string{"pool-a"},
			messages: []*scaleset.RunnerScaleSetMessage{
				started(1, "pool-a", start),
				{Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 2, TotalRunningJobs: 1}},
			},
			want: freelanev1.Problem_KIND_AT_CAPACITY,
		},
		{
			name: "job waits with room in the pool",
			max:  2, wait: slowStart,
			messages: []*scaleset.RunnerScaleSetMessage{assigned(1, start)},
			want:     freelanev1.Problem_KIND_SLOW_START, wantJob: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, scaler, c := newTestFleet(tt.max)
			scaler.runners = tt.runners
			for _, msg := range tt.messages {
				scale(t, f, msg)
			}
			c.advance(tt.wait)
			problems := f.Snapshot().GetProblems()
			if tt.want == freelanev1.Problem_KIND_UNSPECIFIED {
				if len(problems) != 0 {
					t.Fatalf("problems = %v, want none", problems)
				}
				return
			}
			if len(problems) != 1 || problems[0].GetKind() != tt.want || problems[0].GetJobId() != tt.wantJob ||
				problems[0].GetTitle() == "" || problems[0].GetDetail() == "" || !problems[0].GetSince().AsTime().Equal(start) {
				t.Fatalf("problems = %v, want one %v for job %d since %v", problems, tt.want, tt.wantJob, start)
			}
		})
	}
}

func TestScaleReportsScalerErrorsAfterRecording(t *testing.T) {
	f, scaler, _ := newTestFleet(2)
	scaler.err = errors.New("docker is down")
	if err := f.Scale(t.Context(), assigned(1, start)); !errors.Is(err, scaler.err) {
		t.Fatalf("err = %v, want the scaler's", err)
	}
	if len(f.Snapshot().GetJobs()) != 1 {
		t.Fatal("want the job recorded despite the error")
	}
}

func TestChangedClosesOnTheNextScale(t *testing.T) {
	f, _, _ := newTestFleet(2)
	changed := f.Changed()
	select {
	case <-changed:
		t.Fatal("closed before any change")
	default:
	}
	scale(t, f, nil)
	select {
	case <-changed:
	default:
		t.Fatal("still open after a change")
	}
}

func TestSnapshotCarriesPoolAndClocks(t *testing.T) {
	f, _, c := newTestFleet(3)
	c.advance(time.Hour)
	snap := f.Snapshot()
	if snap.GetPool().GetMaxRunners() != 3 || !snap.GetStartedAt().AsTime().Equal(start) || !snap.GetNow().AsTime().Equal(c.t) {
		t.Fatalf("snapshot = %v", snap)
	}
}
