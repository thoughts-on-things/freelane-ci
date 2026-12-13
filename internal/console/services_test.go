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
	"google.golang.org/protobuf/types/known/timestamppb"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/auth"
	"github.com/thoughts-on-things/freelane-ci/internal/github"
	"github.com/thoughts-on-things/freelane-ci/internal/github/githubtest"
	"github.com/thoughts-on-things/freelane-ci/internal/limit"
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
	svc      *Services
	store    *store.Store
	github   *fakeGitHub
	issuer   *githubtest.Issuer
	server   *httptest.Server
	fleet    freelanev1connect.FleetServiceClient
	agents   freelanev1connect.AgentsServiceClient
	sessions freelanev1connect.SessionServiceClient
	audit    freelanev1connect.AuditServiceClient
	capacity freelanev1connect.CapacityServiceClient
}

// asViewer makes a call as viewer mona instead of admin octocat.
func asViewer[T any](msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set("X-Viewer", "1")
	return req
}

// newFixture serves the console as signed-in admin octocat, or viewer mona
// for calls made asViewer. A proxy signs them in.
var testWorkstations = store.Workstations{Scope: "my-org", RunnerGroupID: 1, MaxRunners: 4, Image: "r"}

var testSetup = AgentSetup{URL: "https://agents.example.com", Image: "ghcr.io/thoughts-on-things/freelane-agent:v1.0.0"}

func newFixture(t *testing.T) *fixture {
	return newFixtureLimited(t, nil)
}

func newFixtureLimited(t *testing.T, perRepo *limit.Limiter) *fixture {
	t.Helper()
	s := storetest.New(t)
	must(t, s.SyncPools(t.Context(), []store.Pool{
		{Name: "pool", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 2},
		{Name: "repo-pool", Scope: "my-org/app", RunnerGroupID: 1, Arch: "amd64", Image: "r", MaxRunners: 2},
	}, &testWorkstations))
	issuer := githubtest.NewIssuer(t)
	gh := &fakeGitHub{}
	public, _ := url.Parse("https://ci.example.com")
	a := auth.New(auth.Config{PublicURL: public}, s, time.Now, slog.New(slog.DiscardHandler))
	svc := New(s, gh, github.NewOIDC(issuer.Server.URL, "https://ci.example.com", issuer.Server.Client(), func() time.Time { return t0 }),
		a, testSetup, &testWorkstations, func() time.Time { return t0 }, slog.New(slog.DiscardHandler))
	signedIn := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user := auth.User{Login: "octocat", Admin: true}
			if r.Header.Get("X-Viewer") != "" {
				user = auth.User{Login: "mona"}
			}
			h.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), user)))
		})
	}
	mux := http.NewServeMux()
	for _, route := range []func() (string, http.Handler){
		func() (string, http.Handler) { return freelanev1connect.NewFleetServiceHandler(svc) },
		func() (string, http.Handler) { return freelanev1connect.NewAgentsServiceHandler(svc) },
		func() (string, http.Handler) { return freelanev1connect.NewSessionServiceHandler(svc) },
		func() (string, http.Handler) { return freelanev1connect.NewAuditServiceHandler(svc) },
	} {
		path, h := route()
		mux.Handle(path, signedIn(h))
	}
	path, capacity := freelanev1connect.NewCapacityServiceHandler(svc)
	mux.Handle(path, svc.VerifyWorkflow(perRepo, capacity))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &fixture{
		store: s, github: gh, issuer: issuer, server: server, svc: svc,
		fleet:    freelanev1connect.NewFleetServiceClient(server.Client(), server.URL),
		agents:   freelanev1connect.NewAgentsServiceClient(server.Client(), server.URL),
		sessions: freelanev1connect.NewSessionServiceClient(server.Client(), server.URL),
		audit:    freelanev1connect.NewAuditServiceClient(server.Client(), server.URL),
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
	must(t, f.store.RecordJob(t.Context(), store.Job{ID: 1, FinishedAt: t0.Add(time.Minute), Result: "succeeded"}, t0))
	active, err := f.fleet.ListJobs(t.Context(), connect.NewRequest(&freelanev1.ListJobsRequest{ActiveSince: timestamppb.New(t0.Add(2 * time.Minute))}))
	must(t, err)
	if len(active.Msg.Jobs) != 2 || active.Msg.Jobs[1].Id != 2 {
		t.Fatalf("active since = %v, want the two unfinished jobs", active.Msg.Jobs)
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
	if !strings.HasPrefix(created.Msg.Token, token.Enrollment) || !created.Msg.ExpiresAt.AsTime().Equal(t0.Add(EnrollmentTTL)) ||
		created.Msg.ServerUrl != testSetup.URL || created.Msg.AgentImage != testSetup.Image {
		t.Fatalf("token = %+v", created.Msg)
	}
	agent, err := f.store.Enroll(ctx, token.Hash(created.Msg.Token), []byte("c"), "", t0)
	must(t, err)
	_, err = f.agents.CreateEnrollmentToken(ctx, connect.NewRequest(&freelanev1.CreateEnrollmentTokenRequest{Name: "homelab-1"}))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("taken name: %v", err)
	}

	must(t, f.store.SaveOffer(ctx, agent.ID, store.Offer{Arch: "amd64", Slots: 1, Pools: []string{"pool"}}, t0))
	must(t, f.store.PlaceRunner(ctx, store.Runner{Name: "pool-a", Pool: "pool", AgentID: agent.ID}, t0))
	claimed, err := f.store.ClaimPending(ctx, agent.ID, t0)
	must(t, err)
	must(t, f.store.RegisterRunner(ctx, claimed[0], 9, t0))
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
	agent, err := f.store.Enroll(ctx, []byte("t"), []byte("c"), "", t0)
	must(t, err)
	must(t, f.store.SaveOffer(ctx, agent.ID, store.Offer{Arch: "amd64", Slots: 4, Pools: []string{"pool", "repo-pool"}}, t0))

	ask := func(pool string, claims map[string]any) (int32, error) { return f.ask(t, pool, claims) }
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

// ask reads a pool's capacity as a private my-org/app workflow, with claims changed.
func (f *fixture) ask(t *testing.T, pool string, claims map[string]any) (int32, error) {
	t.Helper()
	claim := map[string]any{
		"iss": f.issuer.Server.URL, "aud": "https://ci.example.com", "exp": t0.Add(time.Minute).Unix(),
		"repository": "my-org/app", "repository_owner": "my-org", "repository_visibility": "private",
	}
	for k, v := range claims {
		claim[k] = v
	}
	req := connect.NewRequest(&freelanev1.GetCapacityRequest{Pool: pool})
	req.Header().Set("Authorization", "Bearer "+githubtest.Sign(t, githubtest.Kid, f.issuer.Key, claim))
	resp, err := f.capacity.GetCapacity(t.Context(), req)
	if err != nil {
		return 0, err
	}
	return resp.Msg.FreeSlots, nil
}

func TestCapacityChecksTheTokenBeforeTheBody(t *testing.T) {
	f := newFixture(t)
	resp, err := http.Post(f.server.URL+freelanev1connect.CapacityServiceGetCapacityProcedure, "application/json", strings.NewReader("not json"))
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a malformed body without a token: %d, want 401 before it is parsed", resp.StatusCode)
	}
}

func TestCapacityIsThrottledPerRepository(t *testing.T) {
	f := newFixtureLimited(t, limit.New(limit.Rate{Burst: 1, Every: time.Minute}, func() time.Time { return t0 }))
	if _, err := f.ask(t, "pool", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ask(t, "pool", nil); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("second read: %v, want resource exhausted", err)
	}
	if _, err := f.ask(t, "pool", map[string]any{"repository": "my-org/site"}); err != nil {
		t.Fatalf("another repository: %v", err)
	}
}

func TestViewersOnlyView(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	session, err := f.sessions.GetSession(ctx, asViewer(&freelanev1.GetSessionRequest{}))
	must(t, err)
	if session.Msg.Login != "mona" || session.Msg.Admin {
		t.Fatalf("session = %+v, want viewer mona", session.Msg)
	}
	must(t, f.store.CreateEnrollmentToken(ctx, token.Hash("t"), "server", "octocat", t0.Add(time.Hour)))
	server, err := f.store.Enroll(ctx, token.Hash("t"), []byte("c"), "", t0)
	must(t, err)
	calls := map[string]func() error{
		"enroll": func() error {
			_, err := f.agents.CreateEnrollmentToken(ctx, asViewer(&freelanev1.CreateEnrollmentTokenRequest{Name: "box"}))
			return err
		},
		"revoke": func() error {
			_, err := f.agents.RevokeAgent(ctx, asViewer(&freelanev1.RevokeAgentRequest{Id: server.ID}))
			return err
		},
		"audit": func() error {
			_, err := f.audit.ListAuditEvents(ctx, asViewer(&freelanev1.ListAuditEventsRequest{}))
			return err
		},
		"pause a server": func() error {
			_, err := f.agents.PauseAgent(ctx, asViewer(&freelanev1.PauseAgentRequest{Id: server.ID}))
			return err
		},
		"sign everyone out": func() error {
			_, err := f.sessions.SignOutEveryone(ctx, asViewer(&freelanev1.SignOutEveryoneRequest{}))
			return err
		},
	}
	for name, call := range calls {
		if err := call(); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s as a viewer: %v, want permission denied", name, err)
		}
	}
	if _, err := f.fleet.ListJobs(ctx, asViewer(&freelanev1.ListJobsRequest{})); err != nil {
		t.Fatalf("a viewer can't list jobs: %v", err)
	}
}

func TestAuditLog(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	created, err := f.agents.CreateEnrollmentToken(ctx, connect.NewRequest(&freelanev1.CreateEnrollmentTokenRequest{Name: "box"}))
	must(t, err)
	agent, err := f.store.Enroll(ctx, token.Hash(created.Msg.Token), []byte("c"), "192.0.2.8", t0)
	must(t, err)
	_, err = f.agents.RevokeAgent(ctx, connect.NewRequest(&freelanev1.RevokeAgentRequest{Id: agent.ID}))
	must(t, err)

	first, err := f.audit.ListAuditEvents(ctx, connect.NewRequest(&freelanev1.ListAuditEventsRequest{PageSize: 2}))
	must(t, err)
	rest, err := f.audit.ListAuditEvents(ctx, connect.NewRequest(&freelanev1.ListAuditEventsRequest{PageToken: first.Msg.NextPageToken}))
	must(t, err)
	var got []string
	for _, e := range append(first.Msg.Events, rest.Msg.Events...) {
		got = append(got, strings.Join([]string{e.Actor, e.Action, e.Subject, e.Ip}, " "))
	}
	want := []string{
		"octocat agent_revoked box ",
		"box agent_enrolled token from octocat 192.0.2.8",
		"octocat enrollment_token_created box ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") || rest.Msg.NextPageToken != "" {
		t.Fatalf("audit log, newest first:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestSignOutEveryoneNeedsGitHubSignIn(t *testing.T) {
	f := newFixture(t)
	_, err := f.sessions.SignOutEveryone(t.Context(), connect.NewRequest(&freelanev1.SignOutEveryoneRequest{}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("with a sign-in proxy: %v, want failed precondition", err)
	}
}
