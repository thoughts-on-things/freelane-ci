package agent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/engine"
)

const credential = "flagent_secret"

// fakeControl is the control plane's AgentService. Each Connect sends the
// commands queued on its channel; Report records requests.
type fakeControl struct {
	freelanev1connect.UnimplementedAgentServiceHandler
	commands chan *freelanev1.ConnectResponse
	refuse   error

	mu       sync.Mutex
	connects int
	reports  []*freelanev1.ReportRequest
	remove   []string
	enrolls  int
}

func (f *fakeControl) Enroll(_ context.Context, req *connect.Request[freelanev1.EnrollRequest]) (*connect.Response[freelanev1.EnrollResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enrolls++
	if req.Msg.Token != "flenroll_ok" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("unknown token"))
	}
	return connect.NewResponse(&freelanev1.EnrollResponse{AgentId: "agent-1", Name: "box", Credential: credential}), nil
}

func (f *fakeControl) Connect(ctx context.Context, req *connect.Request[freelanev1.ConnectRequest], stream *connect.ServerStream[freelanev1.ConnectResponse]) error {
	if req.Header().Get("Authorization") != "Bearer "+credential {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("bad credential"))
	}
	f.mu.Lock()
	f.connects++
	f.mu.Unlock()
	if f.refuse != nil {
		return f.refuse
	}
	if err := stream.Send(ping(time.Hour)); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case cmd, ok := <-f.commands:
			if !ok {
				return nil // ends this stream
			}
			if err := stream.Send(cmd); err != nil {
				return err
			}
		}
	}
}

func (f *fakeControl) Report(_ context.Context, req *connect.Request[freelanev1.ReportRequest]) (*connect.Response[freelanev1.ReportResponse], error) {
	if req.Header().Get("Authorization") != "Bearer "+credential {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("bad credential"))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reports = append(f.reports, req.Msg)
	remove := f.remove
	f.remove = nil
	return connect.NewResponse(&freelanev1.ReportResponse{Remove: remove}), nil
}

func (f *fakeControl) lastReport() *freelanev1.ReportRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.reports) == 0 {
		return nil
	}
	return f.reports[len(f.reports)-1]
}

// fakeEngine keeps containers in memory.
type fakeEngine struct {
	mu         sync.Mutex
	containers []engine.Container
	started    []engine.Runner
	failStart  error
	gate       chan struct{} // when set, Start waits for it to close
}

func (e *fakeEngine) Start(_ context.Context, r engine.Runner) error {
	if e.gate != nil {
		<-e.gate
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failStart != nil {
		return e.failStart
	}
	e.started = append(e.started, r)
	e.containers = append(e.containers, engine.Container{Name: r.Name, Pool: r.Pool, Addr: "172.20.0.9"})
	return nil
}

func (e *fakeEngine) startedRunners() []engine.Runner {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.started)
}

func (e *fakeEngine) Remove(_ context.Context, name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.containers = slices.DeleteFunc(e.containers, func(c engine.Container) bool { return c.Name == name })
	return nil
}

func (e *fakeEngine) List(context.Context) ([]engine.Container, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.containers), nil
}

func (e *fakeEngine) names() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var names []string
	for _, c := range e.containers {
		names = append(names, c.Name)
	}
	return names
}

func ping(every time.Duration) *freelanev1.ConnectResponse {
	return &freelanev1.ConnectResponse{Command: &freelanev1.ConnectResponse_Ping{Ping: &freelanev1.Ping{ReportEvery: durationpb.New(every)}}}
}

func startCmd(name string) *freelanev1.ConnectResponse {
	return &freelanev1.ConnectResponse{Command: &freelanev1.ConnectResponse_Start{Start: &freelanev1.StartRunner{
		Name: name, Pool: "linux", JitConfig: "jit", Image: "runner:1", NanoCpus: 2e9, MemoryBytes: 4 << 30,
	}}}
}

func removeCmd(name string) *freelanev1.ConnectResponse {
	return &freelanev1.ConnectResponse{Command: &freelanev1.ConnectResponse_Remove{Remove: &freelanev1.RemoveRunner{Name: name}}}
}

type fixture struct {
	control *fakeControl
	engine  *fakeEngine
	url     string
	done    chan error
	cancel  context.CancelFunc

	away  func(context.Context) freelanev1.Away
	busy  func(bool)
	owner string

	mu       sync.Mutex
	observed []engine.Container
}

func newFixture(t *testing.T, control *fakeControl) *fixture {
	t.Helper()
	path, handler := freelanev1connect.NewAgentServiceHandler(control)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &fixture{control: control, engine: &fakeEngine{}, url: server.URL}
}

func (f *fixture) run(t *testing.T, cred string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	f.cancel, f.done = cancel, make(chan error, 1)
	a := New(Config{
		Client:     NewClient(http.DefaultClient, f.url, cred),
		Engine:     f.engine,
		Offer:      &freelanev1.ConnectRequest{Arch: "amd64", Slots: 2, Pools: []string{"linux"}},
		MaxBackoff: 10 * time.Millisecond,
		Away:       f.away,
		Busy:       f.busy,
		Owner:      f.owner,
		Observe: func(c []engine.Container) {
			f.mu.Lock()
			f.observed = c
			f.mu.Unlock()
		},
	})
	go func() { f.done <- a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-f.done; err != nil {
			t.Logf("Run: %v", err)
		}
	})
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStartsRunnersAndReportsThem(t *testing.T) {
	f := newFixture(t, &fakeControl{commands: make(chan *freelanev1.ConnectResponse, 4)})
	f.run(t, credential)
	f.control.commands <- startCmd("linux-1")

	waitFor(t, "a report naming the runner", func() bool {
		r := f.control.lastReport()
		return r != nil && slices.Equal(r.Runners, []string{"linux-1"})
	})
	want := engine.Runner{Name: "linux-1", Pool: "linux", Image: "runner:1", JITConfig: "jit", NanoCPUs: 2e9, Memory: 4 << 30}
	if f.engine.started[0] != want {
		t.Fatalf("started %+v, want %+v", f.engine.started[0], want)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.observed) != 1 || f.observed[0].Addr != "172.20.0.9" {
		t.Fatalf("observed %+v, want the runner's address", f.observed)
	}
}

func TestReportsAwayAndStaysAwakeWhileBusy(t *testing.T) {
	f := newFixture(t, &fakeControl{commands: make(chan *freelanev1.ConnectResponse, 4)})
	var mu sync.Mutex
	var busy []bool
	f.away = func(context.Context) freelanev1.Away { return freelanev1.Away_AWAY_ON_BATTERY }
	f.busy = func(b bool) {
		mu.Lock()
		defer mu.Unlock()
		if len(busy) == 0 || busy[len(busy)-1] != b {
			busy = append(busy, b)
		}
	}
	f.run(t, credential)
	f.control.commands <- startCmd("linux-1")
	waitFor(t, "a report naming the runner", func() bool {
		r := f.control.lastReport()
		return r != nil && len(r.Runners) == 1
	})
	if r := f.control.lastReport(); r.Away != freelanev1.Away_AWAY_ON_BATTERY {
		t.Fatalf("away = %v", r.Away)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(busy) == 0 || !busy[len(busy)-1] {
		t.Fatalf("busy went %v, want it to end busy", busy)
	}
}

func TestReportsFailedStarts(t *testing.T) {
	f := newFixture(t, &fakeControl{commands: make(chan *freelanev1.ConnectResponse, 4)})
	f.engine.failStart = errors.New("no such image")
	f.run(t, credential)
	// A failed start is reported only once. Let the connection's initial
	// report finish first so it can't consume the failure before the next one.
	waitFor(t, "the initial report", func() bool { return f.control.lastReport() != nil })
	f.control.commands <- startCmd("linux-1")

	waitFor(t, "a report naming the failed start", func() bool {
		r := f.control.lastReport()
		return r != nil && slices.Equal(r.Failed, []string{"linux-1"})
	})
}

func TestWorkstationsStartOnlyTheirOwnersRunners(t *testing.T) {
	f := newFixture(t, &fakeControl{commands: make(chan *freelanev1.ConnectResponse, 4)})
	f.owner = "octocat"
	f.run(t, credential)
	waitFor(t, "the initial report", func() bool { return f.control.lastReport() != nil })
	mine, theirs := startCmd("linux-1"), startCmd("linux-2")
	mine.GetStart().Owner = "OctoCat"
	theirs.GetStart().Owner = "mallory"
	f.control.commands <- theirs
	f.control.commands <- mine

	waitFor(t, "the other owner's runner refused", func() bool {
		f.control.mu.Lock()
		defer f.control.mu.Unlock()
		return slices.ContainsFunc(f.control.reports, func(r *freelanev1.ReportRequest) bool { return slices.Equal(r.Failed, []string{"linux-2"}) })
	})
	waitFor(t, "the owner's runner started", func() bool { return len(f.engine.startedRunners()) == 1 })
	if got := f.engine.startedRunners()[0]; got.Name != "linux-1" || got.Owner != "octocat" {
		t.Fatalf("started %+v, want only the owner's runner, with the workstation's own login", got)
	}
}

func TestReportsStartsInFlight(t *testing.T) {
	f := newFixture(t, &fakeControl{commands: make(chan *freelanev1.ConnectResponse, 4)})
	f.engine.gate = make(chan struct{})
	f.run(t, credential)
	f.control.commands <- ping(10 * time.Millisecond)
	f.control.commands <- startCmd("linux-1")

	waitFor(t, "a report naming the start in flight", func() bool {
		r := f.control.lastReport()
		return r != nil && slices.Equal(r.Starting, []string{"linux-1"}) && len(r.Runners) == 0
	})
	close(f.engine.gate)
	waitFor(t, "a report naming the started runner", func() bool {
		r := f.control.lastReport()
		return r != nil && len(r.Starting) == 0 && slices.Equal(r.Runners, []string{"linux-1"})
	})
}

func TestRemovesWhatTheControlPlaneSays(t *testing.T) {
	control := &fakeControl{commands: make(chan *freelanev1.ConnectResponse, 4), remove: []string{"stray"}}
	f := newFixture(t, control)
	f.engine.containers = []engine.Container{{Name: "stray"}, {Name: "leaving"}, {Name: "kept"}}
	f.run(t, credential)
	control.commands <- removeCmd("leaving")

	waitFor(t, "the stray and leaving containers to go", func() bool {
		return slices.Equal(f.engine.names(), []string{"kept"})
	})
}

func TestReconnectsWhenTheStreamEnds(t *testing.T) {
	control := &fakeControl{commands: make(chan *freelanev1.ConnectResponse)}
	f := newFixture(t, control)
	f.run(t, credential)
	waitFor(t, "the first connection", func() bool {
		control.mu.Lock()
		defer control.mu.Unlock()
		return control.connects == 1
	})
	close(control.commands) // the stream ends; later streams end at once too
	waitFor(t, "a reconnect", func() bool {
		control.mu.Lock()
		defer control.mu.Unlock()
		return control.connects >= 3
	})
}

func TestStopsWhenTheControlPlaneRefusesTheAgent(t *testing.T) {
	for name, tc := range map[string]struct {
		control *fakeControl
		cred    string
	}{
		"revoked credential": {&fakeControl{}, "flagent_revoked"},
		"unknown pool":       {&fakeControl{refuse: connect.NewError(connect.CodeNotFound, errors.New("no pool linux"))}, credential},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, tc.control)
			f.run(t, tc.cred)
			select {
			case err := <-f.done:
				f.done <- err // for the cleanup
				if err == nil {
					t.Fatal("Run returned nil, want the refusal")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Run kept going after a permanent refusal")
			}
		})
	}
}

func TestLoadOrEnroll(t *testing.T) {
	control := &fakeControl{}
	f := newFixture(t, control)
	client := freelanev1connect.NewAgentServiceClient(http.DefaultClient, f.url)
	dir := filepath.Join(t.TempDir(), "state")

	if _, err := LoadOrEnroll(t.Context(), client, dir, ""); err == nil {
		t.Fatal("want an error without a token or a saved identity")
	}
	if _, err := LoadOrEnroll(t.Context(), client, dir, "flenroll_bad"); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("bad token: %v, want PermissionDenied", err)
	}
	id, err := LoadOrEnroll(t.Context(), client, dir, "flenroll_ok")
	if err != nil {
		t.Fatal(err)
	}
	if id != (Identity{AgentID: "agent-1", Name: "box", Credential: credential}) {
		t.Fatalf("identity = %+v", id)
	}
	info, err := os.Stat(filepath.Join(dir, IdentityFile))
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no Unix modes; the file sits in the user's own profile.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("identity file mode = %v, want 0600", info.Mode().Perm())
	}
	again, err := LoadOrEnroll(t.Context(), client, dir, "flenroll_ok")
	if err != nil || again != id || control.enrolls != 2 {
		t.Fatalf("second load = %+v %v after %d enrolls, want the saved identity without enrolling", again, err, control.enrolls)
	}
}
