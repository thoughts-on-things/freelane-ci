package dispatch

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/archives"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
	"github.com/thoughts-on-things/freelane-ci/internal/token"
)

var (
	t0   = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	must = storetest.Must
)

type fakeGitHub struct {
	mu         sync.Mutex
	nextID     int64
	fail       bool
	onRegister func()
	removed    []int64
}

func (f *fakeGitHub) JITConfig(_ context.Context, scope string, scaleSetID int64, name string) (string, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onRegister != nil {
		f.onRegister()
	}
	if f.fail {
		return "", 0, errors.New("GitHub is down")
	}
	f.nextID++
	return "jit-" + name, f.nextID, nil
}

func (f *fakeGitHub) RemoveRunner(_ context.Context, _ string, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id)
	return nil
}

type fakeBucket struct{}

func (fakeBucket) Presign(method, key string, _ time.Duration) (string, error) {
	return "https://bucket.example.com/" + key + "?method=" + method, nil
}
func (fakeBucket) Delete(context.Context, string) error { return nil }

type fixture struct {
	store  *store.Store
	github *fakeGitHub
	client freelanev1connect.AgentServiceClient
}

var testWorkstations = store.Workstations{Scope: "my-org", RunnerGroupID: 1, MaxRunners: 4, Image: "runner:1"}

func newFixture(t *testing.T, withCache bool) *fixture {
	t.Helper()
	s := storetest.New(t)
	ctx := t.Context()
	must(t, s.SyncPools(ctx, []store.Pool{
		{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "runner:1", NanoCPUs: 2e9, MemoryBytes: 4 << 30, MaxRunners: 2},
		{Name: "arm", Scope: "my-org", RunnerGroupID: 1, Arch: "arm64", Image: "runner:1", MaxRunners: 1},
	}, &testWorkstations))
	must(t, s.SetScaleSetID(ctx, "pool", 77))
	listenCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go s.Listen(listenCtx, func(error) {})

	var a *archives.Archives
	if withCache {
		a = archives.New(fakeBucket{}, "freelane/", 1<<20)
	}
	gh := &fakeGitHub{}
	svc := New(s, gh, Config{Archives: a, Workstations: &testWorkstations, PublicURL: "https://ci.example.com"}, func() time.Time { return t0 }, slog.New(slog.DiscardHandler))
	svc.ping = 50 * time.Millisecond
	mux := http.NewServeMux()
	mux.Handle(freelanev1connect.NewAgentServiceHandler(svc))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &fixture{store: s, github: gh, client: freelanev1connect.NewAgentServiceClient(server.Client(), server.URL)}
}

// enroll returns the credential of a new agent named name.
func (f *fixture) enroll(t *testing.T, name string) (string, string) {
	t.Helper()
	enrollment := token.New(token.Enrollment)
	must(t, f.store.CreateEnrollmentToken(t.Context(), token.Hash(enrollment), name, "octocat", t0.Add(time.Hour)))
	resp, err := f.client.Enroll(t.Context(), connect.NewRequest(&freelanev1.EnrollRequest{Token: enrollment}))
	must(t, err)
	return resp.Msg.AgentId, resp.Msg.Credential
}

func withCredential[T any](msg *T, credential string) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set("Authorization", "Bearer "+credential)
	return req
}

func code(err error) connect.Code { return connect.CodeOf(err) }

func TestEnroll(t *testing.T) {
	f := newFixture(t, false)
	enrollment := token.New(token.Enrollment)
	must(t, f.store.CreateEnrollmentToken(t.Context(), token.Hash(enrollment), "box", "octocat", t0.Add(time.Hour)))
	resp, err := f.client.Enroll(t.Context(), connect.NewRequest(&freelanev1.EnrollRequest{Token: enrollment}))
	must(t, err)
	if resp.Msg.Name != "box" || !strings.HasPrefix(resp.Msg.Credential, token.Agent) {
		t.Fatalf("enrolled %+v", resp.Msg)
	}
	events, err := f.store.ListAuditEvents(t.Context(), 0, 10)
	must(t, err)
	if len(events) != 1 || events[0].Action != store.AuditAgentEnrolled || events[0].Actor != "box" ||
		events[0].Subject != "token from octocat" || events[0].IP != "127.0.0.1" {
		t.Fatalf("audit = %+v, want box's enrollment from the test's address", events)
	}
	_, err = f.client.Enroll(t.Context(), connect.NewRequest(&freelanev1.EnrollRequest{Token: enrollment}))
	if code(err) != connect.CodePermissionDenied {
		t.Fatalf("reused token: %v, want PermissionDenied", err)
	}
	_, err = f.client.Report(t.Context(), withCredential(&freelanev1.ReportRequest{}, resp.Msg.Credential))
	must(t, err)
	_, err = f.client.Report(t.Context(), withCredential(&freelanev1.ReportRequest{}, token.New(token.Agent)))
	if code(err) != connect.CodeUnauthenticated {
		t.Fatalf("unknown credential: %v, want Unauthenticated", err)
	}
}

func TestConnectChecksTheOffer(t *testing.T) {
	f := newFixture(t, false)
	_, credential := f.enroll(t, "box")
	cases := map[string]struct {
		req  *freelanev1.ConnectRequest
		want connect.Code
	}{
		"unknown pool":     {&freelanev1.ConnectRequest{Arch: "amd64", Slots: 1, Pools: []string{"nope"}}, connect.CodeNotFound},
		"wrong arch":       {&freelanev1.ConnectRequest{Arch: "amd64", Slots: 1, Pools: []string{"arm"}}, connect.CodeInvalidArgument},
		"no slots":         {&freelanev1.ConnectRequest{Arch: "amd64", Pools: []string{"pool"}}, connect.CodeInvalidArgument},
		"no pools":         {&freelanev1.ConnectRequest{Arch: "amd64", Slots: 1}, connect.CodeInvalidArgument},
		"cache, no bucket": {&freelanev1.ConnectRequest{Arch: "amd64", Slots: 1, Pools: []string{"pool"}, Cache: true}, connect.CodeFailedPrecondition},
	}
	for name, c := range cases {
		stream, err := f.client.Connect(t.Context(), withCredential(c.req, credential))
		must(t, err)
		for stream.Receive() {
		}
		if got := code(stream.Err()); got != c.want {
			t.Errorf("%s: %v, want %s", name, stream.Err(), c.want)
		}
	}
}

// commands opens a stream for the agent and returns its commands on a channel.
func (f *fixture) commands(t *testing.T, credential string) <-chan *freelanev1.ConnectResponse {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	stream, err := f.client.Connect(ctx, withCredential(&freelanev1.ConnectRequest{Arch: "amd64", Slots: 2, Pools: []string{"pool"}, Version: "1.0.0"}, credential))
	must(t, err)
	out := make(chan *freelanev1.ConnectResponse, 16)
	go func() {
		for stream.Receive() {
			if stream.Msg().GetPing() == nil {
				out <- stream.Msg()
			}
		}
		close(out)
	}()
	return out
}

func next(t *testing.T, ch <-chan *freelanev1.ConnectResponse) *freelanev1.ConnectResponse {
	t.Helper()
	select {
	case msg, ok := <-ch:
		if !ok {
			t.Fatal("stream ended")
		}
		return msg
	case <-time.After(5 * time.Second):
		t.Fatal("no command")
	}
	return nil
}

func TestConnectStartsAndRemovesRunners(t *testing.T) {
	f := newFixture(t, false)
	agentID, credential := f.enroll(t, "box")
	commands := f.commands(t, credential)
	ctx := t.Context()

	// Wait until the offer is saved, which the agent's first ping follows.
	waitFor(t, func() bool {
		agents, _ := f.store.ListAgents(ctx)
		return len(agents) == 1 && agents[0].Slots == 2
	})
	must(t, f.store.PlaceRunner(ctx, store.Runner{Name: "pool-a", Pool: "pool", AgentID: agentID}, t0))
	start := next(t, commands).GetStart()
	if start == nil || start.Name != "pool-a" || start.JitConfig != "jit-pool-a" || start.Image != "runner:1" || start.MemoryBytes != 4<<30 {
		t.Fatalf("start = %+v", start)
	}
	runners, err := f.store.PoolRunners(ctx, "pool")
	must(t, err)
	if runners[0].State != store.RunnerStarting || runners[0].GitHubRunnerID != 1 {
		t.Fatalf("runner = %+v, want starting with its GitHub ID", runners[0])
	}

	_, err = f.client.Report(ctx, withCredential(&freelanev1.ReportRequest{Runners: []string{"pool-a"}}, credential))
	must(t, err)
	_, err = f.store.MarkRemoving(ctx, "pool-a", store.RunnerIdle, t0)
	must(t, err)
	if remove := next(t, commands).GetRemove(); remove == nil || remove.Name != "pool-a" {
		t.Fatalf("want a removal of pool-a")
	}
}

func TestConnectDiscardsRegistrationAfterRevocation(t *testing.T) {
	for name, fail := range map[string]bool{"registered": false, "registration failed": true} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			id, credential := f.enroll(t, "box")
			must(t, f.store.SaveOffer(ctx, id, store.Offer{Arch: "amd64", Pools: []string{"pool"}, Slots: 2}, t0))
			must(t, f.store.PlaceRunner(ctx, store.Runner{Name: "pool-a", Pool: "pool", AgentID: id}, t0))
			must(t, f.store.PlaceRunner(ctx, store.Runner{Name: "pool-b", Pool: "pool", AgentID: id}, t0))
			f.github.fail = fail
			f.github.onRegister = func() {
				f.github.onRegister = nil
				if _, _, err := f.store.DeleteAgent(ctx, id, t0); err != nil {
					t.Errorf("revoking agent: %v", err)
				}
			}
			stream, err := f.client.Connect(ctx, withCredential(&freelanev1.ConnectRequest{Arch: "amd64", Slots: 2, Pools: []string{"pool"}}, credential))
			must(t, err)
			if !stream.Receive() || stream.Msg().GetPing() == nil {
				t.Fatalf("missing initial ping: %v", stream.Err())
			}
			for stream.Receive() {
				if stream.Msg().GetStart() != nil {
					t.Fatal("sent a runner start to a revoked agent")
				}
			}
			if code(stream.Err()) != connect.CodeUnauthenticated {
				t.Fatalf("stream ended with %v, want Unauthenticated", stream.Err())
			}
			p, err := f.store.GetPool(ctx, "pool")
			must(t, err)
			if !p.StartRetryAt.IsZero() {
				t.Error("revocation put the pool in backoff")
			}
			f.github.mu.Lock()
			defer f.github.mu.Unlock()
			if !fail && (len(f.github.removed) != 1 || f.github.removed[0] != 1) {
				t.Errorf("removed %v, want the abandoned registration", f.github.removed)
			}
		})
	}
}

func TestConnectForgetsRunnersGitHubWontRegister(t *testing.T) {
	f := newFixture(t, false)
	agentID, credential := f.enroll(t, "box")
	f.github.fail = true
	ctx := t.Context()
	_ = f.commands(t, credential)
	waitFor(t, func() bool {
		agents, _ := f.store.ListAgents(ctx)
		return agents[0].Slots == 2
	})
	must(t, f.store.PlaceRunner(ctx, store.Runner{Name: "pool-a", Pool: "pool", AgentID: agentID}, t0))
	waitFor(t, func() bool {
		runners, _ := f.store.PoolRunners(ctx, "pool")
		return len(runners) == 0
	})
	// Placing again at once would fail again in a tight loop: the pool backs off.
	p, err := f.store.GetPool(ctx, "pool")
	must(t, err)
	if !p.StartRetryAt.After(t0) {
		t.Fatalf("StartRetryAt = %v, want a backoff after the failed registration", p.StartRetryAt)
	}
}

func TestReportReconciles(t *testing.T) {
	f := newFixture(t, false)
	agentID, credential := f.enroll(t, "box")
	ctx := t.Context()
	must(t, f.store.SaveOffer(ctx, agentID, store.Offer{Arch: "amd64", Slots: 2, Pools: []string{"pool"}}, t0))
	must(t, f.store.PlaceRunner(ctx, store.Runner{Name: "pool-a", Pool: "pool", AgentID: agentID}, t0))
	claimed, err := f.store.ClaimPending(ctx, agentID, t0)
	must(t, err)
	must(t, f.store.RegisterRunner(ctx, claimed[0], 5, t0))
	_, err = f.client.Report(ctx, withCredential(&freelanev1.ReportRequest{Runners: []string{"pool-a", "stray"}}, credential))
	must(t, err)

	// The idle runner exits without a job: its registration must go.
	resp, err := f.client.Report(ctx, withCredential(&freelanev1.ReportRequest{Runners: []string{"stray"}}, credential))
	must(t, err)
	if len(resp.Msg.Remove) != 1 || resp.Msg.Remove[0] != "stray" {
		t.Fatalf("remove = %v, want the unknown container", resp.Msg.Remove)
	}
	if len(f.github.removed) != 1 || f.github.removed[0] != 5 {
		t.Fatalf("deregistered %v, want the idle runner's registration", f.github.removed)
	}
}

func TestReportFreesFailedStarts(t *testing.T) {
	f := newFixture(t, false)
	agentID, credential := f.enroll(t, "box")
	ctx := t.Context()
	must(t, f.store.SaveOffer(ctx, agentID, store.Offer{Arch: "amd64", Slots: 1, Pools: []string{"pool"}}, t0))
	must(t, f.store.PlaceRunner(ctx, store.Runner{Name: "pool-a", Pool: "pool", AgentID: agentID}, t0))
	claimed, err := f.store.ClaimPending(ctx, agentID, t0)
	must(t, err)
	must(t, f.store.RegisterRunner(ctx, claimed[0], 5, t0))

	_, err = f.client.Report(ctx, withCredential(&freelanev1.ReportRequest{Failed: []string{"pool-a"}}, credential))
	must(t, err)
	if runners, _ := f.store.PoolRunners(ctx, "pool"); len(runners) != 0 {
		t.Fatalf("runners = %v, want the failed start forgotten", runners)
	}
	if len(f.github.removed) != 1 || f.github.removed[0] != 5 {
		t.Fatalf("deregistered %v, want the failed runner's registration", f.github.removed)
	}
}

func TestCache(t *testing.T) {
	f := newFixture(t, true)
	agentID, credential := f.enroll(t, "box")
	otherID, otherCredential := f.enroll(t, "other")
	ctx := t.Context()
	for _, id := range []string{agentID, otherID} {
		must(t, f.store.SaveOffer(ctx, id, store.Offer{Arch: "amd64", Slots: 1, Pools: []string{"pool"}, Cache: true}, t0))
	}
	must(t, f.store.PlaceRunner(ctx, store.Runner{Name: "pool-a", Pool: "pool", AgentID: agentID}, t0))
	_, err := f.store.ClaimPending(ctx, agentID, t0)
	must(t, err)
	caller := &freelanev1.CacheCaller{Runner: "pool-a", Job: "job-guid", ReadScopes: []string{"refs/heads/main"}, WriteScope: "refs/heads/main"}

	_, err = f.client.LookupCache(ctx, withCredential(&freelanev1.LookupCacheRequest{Caller: caller, Key: "k", Version: "v"}, credential))
	if code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("lookup before the job started: %v, want FailedPrecondition", err)
	}
	must(t, f.store.RecordJob(ctx, store.Job{ID: 1, Pool: "pool", Repository: "my-org/app", GitHubJobID: "JOB-GUID", Runner: "pool-a", StartedAt: t0}, t0))

	// A genuine token from a job in another repository carries only refs, such
	// as its own main. Lending those scopes here would let it poison this
	// repository's main cache.
	borrowed := &freelanev1.CacheCaller{Runner: "pool-a", Job: "other-job", ReadScopes: []string{"refs/heads/main"}, WriteScope: "refs/heads/main"}
	_, err = f.client.ReserveCache(ctx, withCredential(&freelanev1.ReserveCacheRequest{Caller: borrowed, Key: "deps-1", Version: "v"}, credential))
	if code(err) != connect.CodePermissionDenied {
		t.Fatalf("reserve with another job's token: %v, want PermissionDenied", err)
	}

	reserved, err := f.client.ReserveCache(ctx, withCredential(&freelanev1.ReserveCacheRequest{Caller: caller, Key: "deps-1", Version: "v"}, credential))
	must(t, err)
	if !reserved.Msg.Ok || !strings.Contains(reserved.Msg.UploadUrl, "freelane/archives/") || reserved.Msg.MaxSizeBytes != 1<<20 {
		t.Fatalf("reserve = %+v", reserved.Msg)
	}
	again, err := f.client.ReserveCache(ctx, withCredential(&freelanev1.ReserveCacheRequest{Caller: caller, Key: "deps-1", Version: "v"}, credential))
	must(t, err)
	if again.Msg.Ok {
		t.Fatal("a second reservation of the same key succeeded")
	}
	_, err = f.client.CommitCache(ctx, withCredential(&freelanev1.CommitCacheRequest{Caller: caller, EntryId: reserved.Msg.EntryId, SizeBytes: 2 << 20}, credential))
	if code(err) != connect.CodeInvalidArgument {
		t.Fatalf("oversized commit: %v, want InvalidArgument", err)
	}
	_, err = f.client.CommitCache(ctx, withCredential(&freelanev1.CommitCacheRequest{Caller: caller, EntryId: reserved.Msg.EntryId, SizeBytes: 10}, credential))
	must(t, err)

	found, err := f.client.LookupCache(ctx, withCredential(&freelanev1.LookupCacheRequest{Caller: caller, Key: "deps-", Version: "v"}, credential))
	must(t, err)
	if !found.Msg.Found || found.Msg.MatchedKey != "deps-1" || !strings.Contains(found.Msg.DownloadUrl, "method=GET") {
		t.Fatalf("lookup = %+v", found.Msg)
	}

	// Another agent can't use this agent's runner to read the repository's caches.
	_, err = f.client.LookupCache(ctx, withCredential(&freelanev1.LookupCacheRequest{Caller: caller, Key: "deps-", Version: "v"}, otherCredential))
	if code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("lookup through another agent: %v, want FailedPrecondition", err)
	}
	readOnly := &freelanev1.CacheCaller{Runner: "pool-a", Job: "job-guid", ReadScopes: []string{"refs/heads/main"}}
	_, err = f.client.ReserveCache(ctx, withCredential(&freelanev1.ReserveCacheRequest{Caller: readOnly, Key: "x", Version: "v"}, credential))
	if code(err) != connect.CodePermissionDenied {
		t.Fatalf("reserve without a write scope: %v, want PermissionDenied", err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
