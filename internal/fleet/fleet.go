// Package fleet records what the autoscaler does so the dashboard can show it:
// the pool's runners, the jobs they run, and problems that need a person.
//
// It keeps state in memory only, so it starts empty after a restart.
package fleet

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/actions/scaleset"
	"github.com/actions/scaleset/listener"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
)

const (
	// keepFinished bounds memory; GitHub keeps the full history.
	keepFinished = 100
	// slowStart is how long a job may wait for a runner, with room in the pool,
	// before it is a problem. Image pulls and container starts take seconds.
	slowStart = 2 * time.Minute
	minutes   = 60
)

// Scaler is the autoscaler as the fleet sees it.
type Scaler interface {
	listener.Scaler
	// Runners names the runners that exist. It is only called right after Scale.
	Runners() []string
}

type minute struct {
	start time.Time
	most  int32
	last  int32
}

// Fleet implements listener.Scaler by recording each message and passing it on.
// Snapshot and Changed are safe to call from any goroutine.
type Fleet struct {
	scaler Scaler
	pool   *freelanev1.Pool
	now    func() time.Time

	mu        sync.Mutex
	started   time.Time
	jobs      map[int64]*freelanev1.Job
	runners   map[string]time.Time
	waiting   int32
	fullSince time.Time
	minutes   []minute
	changed   chan struct{}
}

var _ listener.Scaler = (*Fleet)(nil)

// New returns a Fleet that wraps scaler. pool describes the runner pool and is
// sent as is.
func New(scaler Scaler, pool *freelanev1.Pool, now func() time.Time) *Fleet {
	return &Fleet{
		scaler:  scaler,
		pool:    pool,
		now:     now,
		started: now(),
		jobs:    map[int64]*freelanev1.Job{},
		runners: map[string]time.Time{},
		changed: make(chan struct{}),
	}
}

// Scale records msg, lets the scaler act on it, then records the runners. It
// returns the scaler's error, which stops the listener.
func (f *Fleet) Scale(ctx context.Context, msg *scaleset.RunnerScaleSetMessage) error {
	if msg != nil {
		f.mu.Lock()
		f.record(msg)
		f.mu.Unlock()
	}
	err := f.scaler.Scale(ctx, msg)
	names := f.scaler.Runners()

	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	live := make(map[string]bool, len(names))
	for _, name := range names {
		live[name] = true
		if _, ok := f.runners[name]; !ok {
			f.runners[name] = now
		}
	}
	for name := range f.runners {
		if !live[name] {
			delete(f.runners, name)
		}
	}
	busy := int32(len(f.busyRunners()))
	f.sample(now, busy)
	if f.waiting > 0 && busy >= f.pool.GetMaxRunners() {
		if f.fullSince.IsZero() {
			f.fullSince = now
		}
	} else {
		f.fullSince = time.Time{}
	}
	f.prune()
	close(f.changed)
	f.changed = make(chan struct{})
	return err
}

// Changed returns a channel that closes at the next change.
func (f *Fleet) Changed() <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.changed
}

func (f *Fleet) record(msg *scaleset.RunnerScaleSetMessage) {
	for _, m := range msg.JobAvailableMessages {
		f.job(m.JobMessageBase)
	}
	for _, m := range msg.JobAssignedMessages {
		job := f.job(m.JobMessageBase)
		job.AssignedAt = f.stamp(m.ScaleSetAssignTime)
	}
	for _, m := range msg.JobStartedMessages {
		job := f.job(m.JobMessageBase)
		job.Runner = m.RunnerName
		job.StartedAt = f.stamp(m.RunnerAssignTime)
	}
	for _, m := range msg.JobCompletedMessages {
		job := f.job(m.JobMessageBase)
		job.Runner = cmp.Or(m.RunnerName, job.GetRunner())
		job.Result = m.Result
		job.FinishedAt = f.stamp(m.FinishTime)
	}
	if s := msg.Statistics; s != nil {
		f.waiting = int32(max(0, s.TotalAssignedJobs-s.TotalRunningJobs))
	}
}

// job returns the job for m, creating it from the first message that names it.
func (f *Fleet) job(m scaleset.JobMessageBase) *freelanev1.Job {
	job, ok := f.jobs[m.RunnerRequestID]
	if ok {
		return job
	}
	job = &freelanev1.Job{
		Id:         m.RunnerRequestID,
		Repository: m.OwnerName + "/" + m.RepositoryName,
		Workflow:   workflowFile(m.JobWorkflowRef),
		Name:       m.JobDisplayName,
		RunId:      m.WorkflowRunID,
		Event:      m.EventName,
	}
	if !m.QueueTime.IsZero() {
		job.QueuedAt = timestamppb.New(m.QueueTime)
	}
	f.jobs[m.RunnerRequestID] = job
	return job
}

// workflowFile turns owner/repo/.github/workflows/ci.yml@refs/heads/main into ci.yml.
func workflowFile(ref string) string {
	file, _, _ := strings.Cut(ref, "@")
	if file == "" {
		return ""
	}
	return path.Base(file)
}

func (f *Fleet) stamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		t = f.now()
	}
	return timestamppb.New(t)
}

// busyRunners maps each live runner that runs an unfinished job to that job.
func (f *Fleet) busyRunners() map[string]*freelanev1.Job {
	busy := map[string]*freelanev1.Job{}
	for _, job := range f.jobs {
		if _, live := f.runners[job.GetRunner()]; live && job.GetStartedAt() != nil && job.GetFinishedAt() == nil {
			busy[job.GetRunner()] = job
		}
	}
	return busy
}

func (f *Fleet) sample(now time.Time, busy int32) {
	start := now.Truncate(time.Minute)
	if n := len(f.minutes); n > 0 && f.minutes[n-1].start.Equal(start) {
		m := &f.minutes[n-1]
		m.most, m.last = max(m.most, busy), busy
		return
	}
	most := busy
	if n := len(f.minutes); n > 0 {
		// The runners busy at the end of the last sample stayed busy into this minute.
		most = max(most, f.minutes[n-1].last)
	}
	f.minutes = append(f.minutes, minute{start: start, most: most, last: busy})
	if len(f.minutes) > minutes {
		f.minutes = slices.Delete(f.minutes, 0, len(f.minutes)-minutes)
	}
}

func (f *Fleet) prune() {
	var finished []*freelanev1.Job
	for _, job := range f.jobs {
		if job.GetFinishedAt() != nil {
			finished = append(finished, job)
		}
	}
	if len(finished) <= keepFinished {
		return
	}
	slices.SortFunc(finished, func(a, b *freelanev1.Job) int {
		return a.GetFinishedAt().AsTime().Compare(b.GetFinishedAt().AsTime())
	})
	for _, job := range finished[:len(finished)-keepFinished] {
		delete(f.jobs, job.GetId())
	}
}

// Snapshot returns a copy of the fleet as it is now.
func (f *Fleet) Snapshot() *freelanev1.Fleet {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()

	busy := f.busyRunners()
	runners := make([]*freelanev1.Runner, 0, len(f.runners))
	for name, since := range f.runners {
		runner := &freelanev1.Runner{Name: name, Since: timestamppb.New(since)}
		if job, ok := busy[name]; ok {
			runner.Busy, runner.JobId = true, job.GetId()
		}
		runners = append(runners, runner)
	}
	slices.SortFunc(runners, func(a, b *freelanev1.Runner) int { return strings.Compare(a.GetName(), b.GetName()) })

	jobs := make([]*freelanev1.Job, 0, len(f.jobs))
	for _, job := range f.jobs {
		jobs = append(jobs, proto.CloneOf(job))
	}
	slices.SortFunc(jobs, newestFirst)

	return &freelanev1.Fleet{
		Pool:          f.pool,
		Runners:       runners,
		Jobs:          jobs,
		Problems:      f.problems(now, int32(len(busy))),
		BusyPerMinute: f.busyPerMinute(now),
		Waiting:       f.waiting,
		StartedAt:     timestamppb.New(f.started),
		Now:           timestamppb.New(now),
	}
}

// newestFirst puts unfinished jobs first, then finished ones, each newest first.
func newestFirst(a, b *freelanev1.Job) int {
	if fa, fb := a.GetFinishedAt() != nil, b.GetFinishedAt() != nil; fa != fb {
		if fa {
			return 1
		}
		return -1
	}
	return cmp.Or(
		latest(b).Compare(latest(a)),
		cmp.Compare(b.GetId(), a.GetId()),
	)
}

func latest(job *freelanev1.Job) time.Time {
	for _, t := range []*timestamppb.Timestamp{job.GetFinishedAt(), job.GetStartedAt(), job.GetAssignedAt(), job.GetQueuedAt()} {
		if t != nil {
			return t.AsTime()
		}
	}
	return time.Time{}
}

// busyPerMinute fills minutes without a sample with the count the previous one ended on.
func (f *Fleet) busyPerMinute(now time.Time) []int32 {
	if len(f.minutes) == 0 {
		return nil
	}
	from := now.Truncate(time.Minute).Add(-(minutes - 1) * time.Minute)
	if first := f.minutes[0].start; first.After(from) {
		from = first
	}
	var values []int32
	var last int32
	i := 0
	for t := from; !t.After(now); t = t.Add(time.Minute) {
		for i < len(f.minutes) && f.minutes[i].start.Before(t) {
			last = f.minutes[i].last
			i++
		}
		if i < len(f.minutes) && f.minutes[i].start.Equal(t) {
			values = append(values, f.minutes[i].most)
			last = f.minutes[i].last
			i++
			continue
		}
		values = append(values, last)
	}
	return values
}

func (f *Fleet) problems(now time.Time, busy int32) []*freelanev1.Problem {
	var problems []*freelanev1.Problem
	if !f.fullSince.IsZero() {
		problems = append(problems, &freelanev1.Problem{
			Kind:  freelanev1.Problem_KIND_AT_CAPACITY,
			Title: "pool is full",
			Detail: fmt.Sprintf("%s waiting while all %s are busy. Raise FREELANE_MAX_RUNNERS to run more at once.",
				count(f.waiting, "job"), count(f.pool.GetMaxRunners(), "runner")),
			Since: timestamppb.New(f.fullSince),
		})
	}
	if busy < f.pool.GetMaxRunners() {
		if job := f.oldestWaiting(); job != nil && now.Sub(job.GetAssignedAt().AsTime()) >= slowStart {
			problems = append(problems, &freelanev1.Problem{
				Kind:  freelanev1.Problem_KIND_SLOW_START,
				Title: "runners are slow to start",
				Detail: fmt.Sprintf("%s · %s has waited %s with room in the pool. The runner image may still be pulling, or the Docker host is overloaded.",
					job.GetRepository(), job.GetName(), now.Sub(job.GetAssignedAt().AsTime()).Round(time.Second)),
				Since: job.GetAssignedAt(),
				JobId: job.GetId(),
			})
		}
	}
	return problems
}

func (f *Fleet) oldestWaiting() *freelanev1.Job {
	var oldest *freelanev1.Job
	for _, job := range f.jobs {
		if job.GetAssignedAt() == nil || job.GetStartedAt() != nil || job.GetFinishedAt() != nil {
			continue
		}
		if oldest == nil || job.GetAssignedAt().AsTime().Before(oldest.GetAssignedAt().AsTime()) {
			oldest = job
		}
	}
	return oldest
}

func count(n int32, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
