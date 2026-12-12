package console

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/auth"
	"github.com/thoughts-on-things/freelane-ci/internal/dispatch"
	"github.com/thoughts-on-things/freelane-ci/internal/github"
	"github.com/thoughts-on-things/freelane-ci/internal/limit"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/token"
)

const (
	// recentJobs is how many finished jobs the live fleet carries.
	recentJobs = 50
	// refresh resends the fleet without a change, so problems that come from
	// time passing show up and proxies keep the stream open.
	refresh = 15 * time.Second
	// settle coalesces bursts of changes into one send.
	settle = 200 * time.Millisecond
	// EnrollmentTTL is how long a new enrollment token works.
	EnrollmentTTL = time.Hour
	maxPageSize   = 200
)

// Read takes a consistent enough snapshot of the store for the dashboard.
func Read(ctx context.Context, s *store.Store, now time.Time) (State, error) {
	var st State
	var err error
	if st.Pools, err = s.ListPools(ctx); err != nil {
		return State{}, err
	}
	if st.Agents, err = s.ListAgents(ctx); err != nil {
		return State{}, err
	}
	if st.Runners, err = s.ListRunners(ctx); err != nil {
		return State{}, err
	}
	if st.Jobs, err = s.LiveJobs(ctx, recentJobs); err != nil {
		return State{}, err
	}
	if st.Listening, err = s.HeldLeases(ctx); err != nil {
		return State{}, err
	}
	st.Now = now
	return st, nil
}

// AgentSetup is what the dashboard needs to write a new machine's agent command.
type AgentSetup struct {
	// URL is the address agents dial; empty when the operator didn't say.
	URL string
	// Image is the agent image matching this control plane.
	Image string
	// Downloads is the directory of agent binaries the control plane serves
	// to workstations. Downloads are off when it doesn't exist.
	Downloads string
	// Installable is set once the control plane found binaries to serve.
	Installable bool
}

// Services holds every console handler.
type Services struct {
	store  *store.Store
	github dispatch.GitHub
	oidc   *github.OIDC
	auth   *auth.Auth
	setup  AgentSetup
	// workstations is nil while workstations are off.
	workstations *store.Workstations
	now          func() time.Time
	logger       *slog.Logger
}

var (
	_ freelanev1connect.FleetServiceHandler    = (*Services)(nil)
	_ freelanev1connect.SessionServiceHandler  = (*Services)(nil)
	_ freelanev1connect.AgentsServiceHandler   = (*Services)(nil)
	_ freelanev1connect.CapacityServiceHandler = (*Services)(nil)
	_ freelanev1connect.AuditServiceHandler    = (*Services)(nil)
)

func New(s *store.Store, gh dispatch.GitHub, oidc *github.OIDC, a *auth.Auth, setup AgentSetup, ws *store.Workstations, now func() time.Time, logger *slog.Logger) *Services {
	return &Services{store: s, github: gh, oidc: oidc, auth: a, setup: setup, workstations: ws, now: now, logger: logger}
}

func (s *Services) internal(doing string, err error) error {
	s.logger.Error(doing, "error", err)
	return connect.NewError(connect.CodeInternal, errors.New(doing+" failed"))
}

// requireAdmin refuses viewers: an enrolled machine receives the org's jobs
// and their secrets, so only admins change who runs them.
func requireAdmin(ctx context.Context) error {
	if !auth.IsAdmin(ctx) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only admins can do this"))
	}
	return nil
}

func (s *Services) Watch(ctx context.Context, _ *connect.Request[freelanev1.WatchRequest], stream *connect.ServerStream[freelanev1.WatchResponse]) error {
	changed, stop := s.store.SubscribeFleet()
	defer stop()
	tick := time.NewTicker(refresh)
	defer tick.Stop()
	for {
		st, err := Read(ctx, s.store, s.now())
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return s.internal("reading the fleet", err)
		}
		if err := stream.Send(&freelanev1.WatchResponse{Fleet: st.Fleet()}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			// The stream outlives the request that opened it, so a user
			// signed out since then stops seeing the fleet.
			if err := s.auth.Recheck(ctx); err != nil {
				return err
			}
		case <-changed:
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(settle):
			}
		}
	}
}

func (s *Services) ListJobs(ctx context.Context, req *connect.Request[freelanev1.ListJobsRequest]) (*connect.Response[freelanev1.ListJobsResponse], error) {
	size, before, err := page(req.Msg.PageSize, req.Msg.PageToken)
	if err != nil {
		return nil, err
	}
	jobs, err := s.store.ListJobs(ctx, store.JobFilter{
		Pool: req.Msg.Pool, Repository: req.Msg.Repository, Limit: size + 1, BeforeID: before, ActiveSince: timeOf(req.Msg.ActiveSince),
	})
	if err != nil {
		return nil, s.internal("listing jobs", err)
	}
	resp := &freelanev1.ListJobsResponse{}
	if len(jobs) > size {
		jobs = jobs[:size]
		resp.NextPageToken = pageToken(jobs[size-1].ID)
	}
	for _, j := range jobs {
		resp.Jobs = append(resp.Jobs, Job(j))
	}
	return connect.NewResponse(resp), nil
}

// page reads a list call's page size and the ID its page token ends before.
func page(size int32, token string) (int, int64, error) {
	n := int(size)
	if n <= 0 || n > maxPageSize {
		n = maxPageSize
	}
	if token == "" {
		return n, 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	id, parseErr := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || parseErr != nil || id <= 0 {
		return 0, 0, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid page token"))
	}
	return n, id, nil
}

func pageToken(lastID int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(lastID, 10)))
}

func (s *Services) GetJob(ctx context.Context, req *connect.Request[freelanev1.GetJobRequest]) (*connect.Response[freelanev1.GetJobResponse], error) {
	job, err := s.store.GetJob(ctx, req.Msg.Id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no job %d", req.Msg.Id))
	}
	if err != nil {
		return nil, s.internal("reading job", err)
	}
	return connect.NewResponse(&freelanev1.GetJobResponse{Job: Job(job)}), nil
}

func (s *Services) GetSession(ctx context.Context, _ *connect.Request[freelanev1.GetSessionRequest]) (*connect.Response[freelanev1.GetSessionResponse], error) {
	return connect.NewResponse(&freelanev1.GetSessionResponse{
		Login: auth.Login(ctx), SignOutPath: s.auth.SignOutPath(), Admin: auth.IsAdmin(ctx), AddWorkstations: s.mayAddWorkstations(ctx),
	}), nil
}

func (s *Services) SignOutEveryone(ctx context.Context, _ *connect.Request[freelanev1.SignOutEveryoneRequest]) (*connect.Response[freelanev1.SignOutEveryoneResponse], error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	ended, err := s.auth.EndAllSessions(ctx)
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return nil, err
	}
	if err != nil {
		return nil, s.internal("signing everyone out", err)
	}
	return connect.NewResponse(&freelanev1.SignOutEveryoneResponse{Ended: ended}), nil
}

func (s *Services) ListAuditEvents(ctx context.Context, req *connect.Request[freelanev1.ListAuditEventsRequest]) (*connect.Response[freelanev1.ListAuditEventsResponse], error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	size, before, err := page(req.Msg.PageSize, req.Msg.PageToken)
	if err != nil {
		return nil, err
	}
	events, err := s.store.ListAuditEvents(ctx, before, size+1)
	if err != nil {
		return nil, s.internal("listing audit events", err)
	}
	resp := &freelanev1.ListAuditEventsResponse{}
	if len(events) > size {
		events = events[:size]
		resp.NextPageToken = pageToken(events[size-1].ID)
	}
	for _, e := range events {
		resp.Events = append(resp.Events, &freelanev1.AuditEvent{Id: e.ID, At: ts(e.At), Actor: e.Actor, Action: e.Action, Subject: e.Subject, Ip: e.IP})
	}
	return connect.NewResponse(resp), nil
}

// AgentName is a valid agent name: it becomes part of container labels and logs.
var AgentName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func (s *Services) CreateEnrollmentToken(ctx context.Context, req *connect.Request[freelanev1.CreateEnrollmentTokenRequest]) (*connect.Response[freelanev1.CreateEnrollmentTokenResponse], error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	name := req.Msg.Name
	if !AgentName.MatchString(name) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name agents with lowercase letters, digits and dashes, such as homelab-1"))
	}
	enrollment := token.New(token.Enrollment)
	expires := s.now().Add(EnrollmentTTL)
	err := s.store.CreateEnrollmentToken(ctx, token.Hash(enrollment), name, auth.Login(ctx), expires)
	if errors.Is(err, store.ErrConflict) {
		return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("an agent named %s exists; revoke it first or pick another name", name))
	}
	if err != nil {
		return nil, s.internal("creating enrollment token", err)
	}
	s.auth.Audit(ctx, store.AuditEnrollmentTokenCreated, name)
	return connect.NewResponse(&freelanev1.CreateEnrollmentTokenResponse{
		Token: enrollment, ExpiresAt: ts(expires), ServerUrl: s.setup.URL, AgentImage: s.setup.Image,
	}), nil
}

func (s *Services) RevokeAgent(ctx context.Context, req *connect.Request[freelanev1.RevokeAgentRequest]) (*connect.Response[freelanev1.RevokeAgentResponse], error) {
	if _, err := s.adminOrOwner(ctx, req.Msg.Id); err != nil {
		return nil, err
	}
	name, runners, err := s.store.DeleteAgent(ctx, req.Msg.Id, s.now())
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such agent"))
	}
	if err != nil {
		return nil, s.internal("revoking agent", err)
	}
	// Its idle runners would otherwise stay registered and take jobs.
	dispatch.DeregisterUnused(ctx, s.store, s.github, runners, s.logger)
	s.auth.Audit(ctx, store.AuditAgentRevoked, name)
	return connect.NewResponse(&freelanev1.RevokeAgentResponse{}), nil
}

type workflowKey struct{}

var errNoToken = errors.New("send the workflow's GitHub OIDC token as a bearer token")

// VerifyWorkflow lets through only calls that carry a valid GitHub Actions
// OIDC token, before anything reads the body, and throttles each repository
// with perRepo. GetCapacity reads the workflow it puts in the context.
func (s *Services) VerifyWorkflow(perRepo *limit.Limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			auth.WriteError(w, connect.NewError(connect.CodeUnauthenticated, errNoToken))
			return
		}
		workflow, err := s.oidc.Verify(r.Context(), raw)
		if errors.Is(err, github.ErrInvalidToken) {
			auth.WriteError(w, connect.NewError(connect.CodeUnauthenticated, err))
			return
		}
		if err != nil {
			s.logger.Error("verifying OIDC token", "error", err)
			auth.WriteError(w, connect.NewError(connect.CodeInternal, errors.New("verifying OIDC token failed")))
			return
		}
		if ok, retry := perRepo.Allow(strings.ToLower(workflow.Repository)); !ok {
			auth.TooMany(w, retry, "too many capacity reads from "+workflow.Repository)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), workflowKey{}, workflow)))
	})
}

// GetCapacity answers workflows of repositories the pool serves. It never
// offers capacity to a public repository, whose pull requests run code from
// anyone. VerifyWorkflow must wrap it.
func (s *Services) GetCapacity(ctx context.Context, req *connect.Request[freelanev1.GetCapacityRequest]) (*connect.Response[freelanev1.GetCapacityResponse], error) {
	workflow, ok := ctx.Value(workflowKey{}).(github.Workflow)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errNoToken)
	}
	if workflow.RepositoryVisibility == "public" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("public repositories never run on self-hosted pools"))
	}
	pool, err := s.store.GetPool(ctx, req.Msg.Pool)
	if errors.Is(err, store.ErrNotFound) || err == nil && !serves(pool.Scope, workflow) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no pool %q serves %s", req.Msg.Pool, workflow.Repository))
	}
	if err != nil {
		return nil, s.internal("reading pool", err)
	}
	st, err := Read(ctx, s.store, s.now())
	if err != nil {
		return nil, s.internal("reading the fleet", err)
	}
	return connect.NewResponse(&freelanev1.GetCapacityResponse{FreeSlots: int32(st.FreeSlots(pool))}), nil
}

// serves reports whether a pool registered to scope takes the workflow's jobs.
func serves(scope string, w github.Workflow) bool {
	if strings.Contains(scope, "/") {
		return strings.EqualFold(scope, w.Repository)
	}
	return strings.EqualFold(scope, w.RepositoryOwner)
}
