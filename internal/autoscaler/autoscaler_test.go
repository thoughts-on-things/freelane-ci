package autoscaler

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/actions/scaleset"
)

type fakeGitHub struct {
	acquired   []int64
	removed    []int64
	busyIDs    map[int64]bool
	nextID     int
	jitFailure error
}

func (f *fakeGitHub) AcquireJobs(_ context.Context, ids []int64) ([]int64, error) {
	f.acquired = append(f.acquired, ids...)
	return ids, nil
}

func (f *fakeGitHub) GenerateJitRunnerConfig(_ context.Context, setting *scaleset.RunnerScaleSetJitRunnerSetting, _ int) (*scaleset.RunnerScaleSetJitRunnerConfig, error) {
	if f.jitFailure != nil {
		return nil, f.jitFailure
	}
	f.nextID++
	return &scaleset.RunnerScaleSetJitRunnerConfig{
		Runner:           &scaleset.RunnerReference{ID: f.nextID, Name: setting.Name},
		EncodedJITConfig: "jit-" + setting.Name,
	}, nil
}

func (f *fakeGitHub) RemoveRunner(_ context.Context, id int64) error {
	if f.busyIDs[id] {
		return errors.New("runner is busy")
	}
	f.removed = append(f.removed, id)
	return nil
}

type fakeBackend struct {
	running      map[string]Runner
	startFailure error
	onStart      func(r *Runner)
}

func (f *fakeBackend) Start(_ context.Context, r Runner) error {
	if f.startFailure != nil {
		return f.startFailure
	}
	r.Addr = "10.0.0." + strings.TrimPrefix(r.Name, "pool-")
	if f.onStart != nil {
		f.onStart(&r)
	}
	f.running[r.Name] = r
	return nil
}

func (f *fakeBackend) Remove(_ context.Context, name string) error {
	delete(f.running, name)
	return nil
}

func (f *fakeBackend) List(context.Context) ([]Runner, error) {
	runners := make([]Runner, 0, len(f.running))
	for _, r := range f.running {
		runners = append(runners, Runner{Name: r.Name, ID: r.ID, Addr: r.Addr})
	}
	return runners, nil
}

func (f *fakeBackend) names() []string {
	names := make([]string, 0, len(f.running))
	for name := range f.running {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func newTestScaler(minRunners, maxRunners int) (*Scaler, *fakeGitHub, *fakeBackend) {
	github := &fakeGitHub{busyIDs: map[int64]bool{}}
	backend := &fakeBackend{running: map[string]Runner{}}
	count := 0
	scaler := New(github, backend, Config{
		ScaleSetID: 7,
		Name:       "pool",
		MinRunners: minRunners,
		MaxRunners: maxRunners,
		NewSuffix: func() string {
			count++
			return fmt.Sprint(count)
		},
	})
	return scaler, github, backend
}

func stats(assigned int) *scaleset.RunnerScaleSetMessage {
	return &scaleset.RunnerScaleSetMessage{Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: assigned}}
}

func TestScaleStartsMinPlusAssignedCappedAtMax(t *testing.T) {
	tests := []struct {
		name     string
		min, max int
		assigned int
		want     int
	}{
		{"idle with no minimum", 0, 5, 0, 0},
		{"one job", 0, 5, 1, 1},
		{"minimum kept warm", 2, 5, 1, 3},
		{"capped at max", 0, 2, 9, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scaler, _, backend := newTestScaler(tt.min, tt.max)
			if err := scaler.Scale(t.Context(), stats(tt.assigned)); err != nil {
				t.Fatal(err)
			}
			if got := len(backend.running); got != tt.want {
				t.Fatalf("running = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestScaleStartsRunnerWithItsOwnJITConfig(t *testing.T) {
	scaler, _, backend := newTestScaler(0, 5)
	if err := scaler.Scale(t.Context(), stats(1)); err != nil {
		t.Fatal(err)
	}
	want := Runner{Name: "pool-1", ID: 1, JITConfig: "jit-pool-1", Addr: "10.0.0.1"}
	if got := backend.running["pool-1"]; got != want {
		t.Fatalf("runner = %+v, want %+v", got, want)
	}
}

func TestScaleAcquiresAvailableJobs(t *testing.T) {
	scaler, github, _ := newTestScaler(0, 5)
	msg := stats(2)
	msg.JobAvailableMessages = []*scaleset.JobAvailable{
		{JobMessageBase: scaleset.JobMessageBase{RunnerRequestID: 11}},
		{JobMessageBase: scaleset.JobMessageBase{RunnerRequestID: 12}},
	}
	if err := scaler.Scale(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(github.acquired, []int64{11, 12}) {
		t.Fatalf("acquired = %v", github.acquired)
	}
}

func TestScaleRemovesRunnerWhenItsJobCompletes(t *testing.T) {
	scaler, _, backend := newTestScaler(0, 5)
	if err := scaler.Scale(t.Context(), stats(2)); err != nil {
		t.Fatal(err)
	}
	msg := stats(1)
	msg.JobCompletedMessages = []*scaleset.JobCompleted{{RunnerName: "pool-1"}}
	if err := scaler.Scale(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	if got := backend.names(); !slices.Equal(got, []string{"pool-2"}) {
		t.Fatalf("running = %v, want [pool-2]", got)
	}
}

func TestScaleKeepsConvergingOnLastStatisticsWhenPollIsEmpty(t *testing.T) {
	scaler, _, backend := newTestScaler(0, 5)
	if err := scaler.Scale(t.Context(), stats(1)); err != nil {
		t.Fatal(err)
	}
	delete(backend.running, "pool-1") // crashed before taking its job
	if err := scaler.Scale(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if got := backend.names(); !slices.Equal(got, []string{"pool-2"}) {
		t.Fatalf("running = %v, want a replacement [pool-2]", got)
	}
}

func TestScaleDeregistersRunnerThatExitedWithoutAJob(t *testing.T) {
	scaler, github, backend := newTestScaler(0, 5)
	if err := scaler.Scale(t.Context(), stats(1)); err != nil {
		t.Fatal(err)
	}
	delete(backend.running, "pool-1")
	if err := scaler.Scale(t.Context(), stats(0)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(github.removed, []int64{1}) {
		t.Fatalf("deregistered = %v, want [1]", github.removed)
	}
}

func TestScaleForgetsBusyRunnerThatExitedWithoutDeregistering(t *testing.T) {
	scaler, github, backend := newTestScaler(0, 5)
	if err := scaler.Scale(t.Context(), stats(1)); err != nil {
		t.Fatal(err)
	}
	started := stats(1)
	started.JobStartedMessages = []*scaleset.JobStarted{{RunnerName: "pool-1"}}
	if err := scaler.Scale(t.Context(), started); err != nil {
		t.Fatal(err)
	}
	delete(backend.running, "pool-1") // ephemeral runners deregister themselves
	if err := scaler.Scale(t.Context(), stats(0)); err != nil {
		t.Fatal(err)
	}
	if len(github.removed) != 0 {
		t.Fatalf("deregistered = %v, want none", github.removed)
	}
}

func TestScaleDownRemovesIdleRunnersOnly(t *testing.T) {
	scaler, github, backend := newTestScaler(0, 5)
	if err := scaler.Scale(t.Context(), stats(2)); err != nil {
		t.Fatal(err)
	}
	started := stats(2)
	started.JobStartedMessages = []*scaleset.JobStarted{{RunnerName: "pool-1"}}
	if err := scaler.Scale(t.Context(), started); err != nil {
		t.Fatal(err)
	}
	if err := scaler.Scale(t.Context(), stats(0)); err != nil {
		t.Fatal(err)
	}
	if got := backend.names(); !slices.Equal(got, []string{"pool-1"}) {
		t.Fatalf("running = %v, want busy [pool-1] kept", got)
	}
	if !slices.Equal(github.removed, []int64{2}) {
		t.Fatalf("deregistered = %v, want [2]", github.removed)
	}
}

func TestScaleDownKeepsRunnerGitHubReportsBusy(t *testing.T) {
	scaler, github, backend := newTestScaler(0, 5)
	if err := scaler.Scale(t.Context(), stats(1)); err != nil {
		t.Fatal(err)
	}
	github.busyIDs[1] = true // job started, message not delivered yet
	if err := scaler.Scale(t.Context(), stats(0)); err != nil {
		t.Fatal(err)
	}
	if got := backend.names(); !slices.Equal(got, []string{"pool-1"}) {
		t.Fatalf("running = %v, want [pool-1] kept", got)
	}
}

func TestScaleDownRetriesAfterAFailedRemoval(t *testing.T) {
	scaler, github, backend := newTestScaler(0, 5)
	if err := scaler.Scale(t.Context(), stats(1)); err != nil {
		t.Fatal(err)
	}
	github.busyIDs[1] = true // timeout, 5xx, or a job GitHub just assigned
	if err := scaler.Scale(t.Context(), stats(0)); err != nil {
		t.Fatal(err)
	}
	github.busyIDs[1] = false
	if err := scaler.Scale(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if len(backend.running) != 0 {
		t.Fatalf("running = %v, want the idle runner removed on retry", backend.names())
	}
}

func TestScaleAdoptsRunnersFromAPreviousRun(t *testing.T) {
	scaler, _, backend := newTestScaler(0, 5)
	backend.running["pool-old"] = Runner{Name: "pool-old", ID: 40}
	if err := scaler.Scale(t.Context(), stats(1)); err != nil {
		t.Fatal(err)
	}
	if got := backend.names(); !slices.Equal(got, []string{"pool-old"}) {
		t.Fatalf("running = %v, want the adopted runner only", got)
	}
}

func TestScaleReturnsStartErrorsAndDeregisters(t *testing.T) {
	scaler, github, backend := newTestScaler(0, 5)
	backend.startFailure = errors.New("no such image")
	if err := scaler.Scale(t.Context(), stats(1)); err == nil {
		t.Fatal("want error")
	}
	if !slices.Equal(github.removed, []int64{1}) {
		t.Fatalf("deregistered = %v, want [1]", github.removed)
	}
}

func TestScaleReturnsJITErrors(t *testing.T) {
	scaler, github, _ := newTestScaler(0, 5)
	github.jitFailure = errors.New("forbidden")
	if err := scaler.Scale(t.Context(), stats(1)); err == nil {
		t.Fatal("want error")
	}
}

func TestRunnersListsTrackedRunnersByName(t *testing.T) {
	scaler, _, _ := newTestScaler(0, 5)
	if err := scaler.Scale(t.Context(), stats(2)); err != nil {
		t.Fatal(err)
	}
	if got := scaler.Runners(); !slices.Equal(got, []string{"pool-1", "pool-2"}) {
		t.Fatalf("Runners() = %v, want [pool-1 pool-2]", got)
	}
}

func TestScaleReportsTheRepositoryEachBusyRunnerAddressServes(t *testing.T) {
	scaler, _, _ := newTestScaler(0, 5)
	var published map[string]string
	scaler.cfg.Jobs = func(byAddr map[string]string) { published = byAddr }
	if err := scaler.Scale(t.Context(), stats(2)); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"10.0.0.1": "", "10.0.0.2": ""}; !maps.Equal(published, want) {
		t.Fatalf("jobs = %v, want runners without repositories before a job starts", published)
	}
	started := stats(2)
	started.JobStartedMessages = []*scaleset.JobStarted{{
		RunnerName:     "pool-2",
		JobMessageBase: scaleset.JobMessageBase{OwnerName: "my-org", RepositoryName: "app"},
	}}
	if err := scaler.Scale(t.Context(), started); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"10.0.0.1": "", "10.0.0.2": "my-org/app"}; !maps.Equal(published, want) {
		t.Fatalf("jobs = %v, want %v", published, want)
	}
	done := stats(1)
	done.JobCompletedMessages = []*scaleset.JobCompleted{{RunnerName: "pool-2"}}
	if err := scaler.Scale(t.Context(), done); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"10.0.0.1": ""}; !maps.Equal(published, want) {
		t.Fatalf("jobs = %v, want %v after the job completes", published, want)
	}
}

func TestScaleNeverReportsAnAddressAnExitedRunnerHandedOn(t *testing.T) {
	scaler, _, backend := newTestScaler(0, 5)
	var published map[string]string
	scaler.cfg.Jobs = func(byAddr map[string]string) { published = byAddr }
	if err := scaler.Scale(t.Context(), stats(1)); err != nil {
		t.Fatal(err)
	}
	started := stats(1)
	started.JobStartedMessages = []*scaleset.JobStarted{{
		RunnerName:     "pool-1",
		JobMessageBase: scaleset.JobMessageBase{OwnerName: "my-org", RepositoryName: "app"},
	}}
	if err := scaler.Scale(t.Context(), started); err != nil {
		t.Fatal(err)
	}
	// pool-1 exits while the next runner starts, and Docker reuses its address.
	backend.onStart = func(r *Runner) {
		delete(backend.running, "pool-1")
		r.Addr = "10.0.0.1"
	}
	if err := scaler.Scale(t.Context(), stats(2)); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"10.0.0.1": ""}; !maps.Equal(published, want) {
		t.Fatalf("jobs = %v, want the address to belong to the new runner, with no job yet", published)
	}
}
