package console

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/auth"
	"github.com/thoughts-on-things/freelane-ci/internal/github"
	"github.com/thoughts-on-things/freelane-ci/internal/github/githubtest"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
	"github.com/thoughts-on-things/freelane-ci/internal/token"
)

var must = storetest.Must

type fakeGitHub struct {
	mu      sync.Mutex
	removed []int64
}

func (f *fakeGitHub) JITConfig(context.Context, string, int64, string) (string, int64, error) {
	return "", 0, nil
}

func (f *fakeGitHub) RemoveRunner(_ context.Context, _ string, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id)
	return nil
}

type fixture struct {
	store    *store.Store
	github   *fakeGitHub
	issuer   *githubtest.Issuer
	server   *httptest.Server
	fleet    freelanev1connect.FleetServiceClient
	agents   freelanev1connect.AgentsServiceClient
	capacity freelanev1connect.CapacityServiceClient
}

// newFixture serves the console as signed-in octocat.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	s := storetest.New(t)
	must(t, s.SyncPools(t.Context(), []store.Pool{
		{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 2},
		{Name: "repo-pool", Scope: "my-org/app", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 2},
	}))
	issuer := githubtest.NewIssuer(t)
	gh := &fakeGitHub{}
	public, _ := url.Parse("https://ci.example.com")
	a := auth.New(auth.Config{PublicURL: public}, s, time.Now, slog.New(slog.DiscardHandler))
	svc := New(s, gh, github.NewOIDC(issuer.Server.URL, "https://ci.example.com", issuer.Server.Client(), func() time.Time { return t0 }),
		a, func() time.Time { return t0 }, slog.New(slog.DiscardHandler))
	signedIn := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.ServeHTTP(w, r.WithContext(auth.WithLogin(r.Context(), "octocat")))
		})
	}
	mux := http.NewServeMux()
	for _, route := range []func() (string, http.Handler){
		func() (string, http.Handler) { return freelanev1connect.NewFleetServiceHandler(svc) },
		func() (string, http.Handler) { return freelanev1connect.NewAgentsServiceHandler(svc) },
	} {
		path, h := route()
		mux.Handle(path, signedIn(h))
	}
	mux.Handle(freelanev1connect.NewCapacityServiceHandler(svc))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &fixture{
		store: s, github: gh, issuer: issuer, server: server,
		fleet:    freelanev1connect.NewFleetServiceClient(server.Client(), server.URL),
		agents:   freelanev1connect.NewAgentsServiceClient(server.Client(), server.URL),
		capacity: freelanev1connect.NewCapacityServiceClient(server.Client(), server.URL),
	}
}

func TestListJobsPages(t *testing.T) {
	f := newFixture(t)
	for id := int64(1); id <= 3; id++ {
		must(t, f.store.RecordJob(t.Context(), store.Job{ID: id, Pool: "pool", Repository: "my-org/app", QueuedAt: t0}, t0))
	}
	first, err := f.fleet.ListJobs(t.Context(), connect.NewRequest(&freelanev1.ListJobsRequest{PageSize: 2}))
	must(t, err)
	second, err := f.fleet.ListJobs(t.Context(), connect.NewRequest(&freelanev1.ListJobsRequest{PageSize: 2, PageToken: first.Msg.NextPageToken}))
	must(t, err)
	if len(first.Msg.Jobs) != 2 || first.Msg.NextPageToken == "" || len(second.Msg.Jobs) != 1 || second.Msg.Jobs[0].Id != 1 || second.Msg.NextPageToken != "" {
		t.Fatalf("pages = %v / %v", first.Msg, second.Msg)
	}
	_, err = f.fleet.ListJobs(t.Context(), connect.NewRequest(&freelanev1.ListJobsRequest{PageToken: "!!"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad token: %v", err)
	}
	_, err = f.fleet.GetJob(t.Context(), connect.NewRequest(&freelanev1.GetJobRequest{Id: 99}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing job: %v", err)
	}
}

func TestWatchSendsChanges(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go f.store.Listen(ctx, func(error) {})
	stream, err := f.fleet.Watch(ctx, connect.NewRequest(&freelanev1.WatchRequest{}))
	must(t, err)
	if !stream.Receive() || len(stream.Msg().Fleet.Pools) != 2 {
		t.Fatalf("first fleet: %v %v", stream.Msg(), stream.Err())
	}
	must(t, f.store.RecordJob(t.Context(), store.Job{ID: 1, Pool: "pool", Repository: "my-org/app", AssignedAt: t0}, t0))
	for stream.Receive() {
		if len(stream.Msg().Fleet.Jobs) == 1 {
			return
		}
	}
	t.Fatalf("stream ended without the job: %v", stream.Err())
}

func TestEnrollmentAndRevocation(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	_, err := f.agents.CreateEnrollmentToken(ctx, connect.NewRequest(&freelanev1.CreateEnrollmentTokenRequest{Name: "Bad Name"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad name: %v", err)
	}
	created, err := f.agents.CreateEnrollmentToken(ctx, connect.NewRequest(&freelanev1.CreateEnrollmentTokenRequest{Name: "homelab-1"}))
	must(t, err)
	if !strings.HasPrefix(created.Msg.Token, token.Enrollment) || !created.Msg.ExpiresAt.AsTime().Equal(t0.Add(EnrollmentTTL)) {
		t.Fatalf("token = %+v", created.Msg)
	}
	agent, err := f.store.Enroll(ctx, token.Hash(created.Msg.Token), []byte("c"), t0)
	must(t, err)
	_, err = f.agents.CreateEnrollmentToken(ctx, connect.NewRequest(&freelanev1.CreateEnrollmentTokenRequest{Name: "homelab-1"}))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("taken name: %v", err)
	}

	must(t, f.store.SaveOffer(ctx, agent.ID, store.Offer{Arch: "amd64", Slots: 1, Pools: []string{"pool"}}, t0))
	must(t, f.store.PlaceRunner(ctx, store.Runner{Name: "pool-a", Pool: "pool", AgentID: agent.ID}, t0))
	_, err = f.store.ClaimPending(ctx, agent.ID, t0)
	must(t, err)
	must(t, f.store.SetGitHubRunnerID(ctx, "pool-a", 9))
	_, err = f.agents.RevokeAgent(ctx, connect.NewRequest(&freelanev1.RevokeAgentRequest{Id: agent.ID}))
	must(t, err)
	if len(f.github.removed) != 1 || f.github.removed[0] != 9 {
		t.Fatalf("deregistered %v, want the revoked agent's runner", f.github.removed)
	}
	if _, err := f.store.AgentByCredential(ctx, []byte("c")); err == nil {
		t.Fatal("the revoked credential still works")
	}
}

func TestGetCapacity(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	must(t, f.store.CreateEnrollmentToken(ctx, []byte("t"), "box", "octocat", t0.Add(time.Hour)))
	agent, err := f.store.Enroll(ctx, []byte("t"), []byte("c"), t0)
	must(t, err)
	must(t, f.store.SaveOffer(ctx, agent.ID, store.Offer{Arch: "amd64", Slots: 4, Pools: []string{"pool", "repo-pool"}}, t0))

	ask := func(pool string, claims map[string]any) (int32, error) {
		claim := map[string]any{
			"iss": f.issuer.Server.URL, "aud": "https://ci.example.com", "exp": t0.Add(time.Minute).Unix(),
			"repository": "my-org/app", "repository_owner": "my-org", "repository_visibility": "private",
		}
		for k, v := range claims {
			claim[k] = v
		}
		req := connect.NewRequest(&freelanev1.GetCapacityRequest{Pool: pool})
		req.Header().Set("Authorization", "Bearer "+githubtest.Sign(t, githubtest.Kid, f.issuer.Key, claim))
		resp, err := f.capacity.GetCapacity(ctx, req)
		if err != nil {
			return 0, err
		}
		return resp.Msg.FreeSlots, nil
	}
	if free, err := ask("pool", nil); err != nil || free != 2 {
		t.Fatalf("org pool: %d, %v; want max_runners 2", free, err)
	}
	if free, err := ask("repo-pool", nil); err != nil || free != 2 {
		t.Fatalf("repository pool: %d, %v", free, err)
	}
	cases := map[string]struct {
		pool   string
		claims map[string]any
		want   connect.Code
	}{
		"other org":           {"pool", map[string]any{"repository": "evil/app", "repository_owner": "evil"}, connect.CodeNotFound},
		"other repository":    {"repo-pool", map[string]any{"repository": "my-org/site"}, connect.CodeNotFound},
		"unknown pool":        {"nope", nil, connect.CodeNotFound},
		"public repository":   {"pool", map[string]any{"repository_visibility": "public"}, connect.CodePermissionDenied},
		"token for elsewhere": {"pool", map[string]any{"aud": "https://other.example.com"}, connect.CodeUnauthenticated},
	}
	for name, c := range cases {
		if _, err := ask(c.pool, c.claims); connect.CodeOf(err) != c.want {
			t.Errorf("%s: %v, want %s", name, err, c.want)
		}
	}
	_, err = f.capacity.GetCapacity(ctx, connect.NewRequest(&freelanev1.GetCapacityRequest{Pool: "pool"}))
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("no token: %v", err)
	}
}
