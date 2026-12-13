// Package dispatch serves the agent API: it enrolls agents, starts the
// runners pools place on them, reconciles what they report and answers their
// cache lookups.
package dispatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/archives"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/token"
)

const (
	// StartTimeout is how long a runner may take to start, including the
	// image pull, before it counts as failed.
	StartTimeout = 10 * time.Minute
	// startGrace is how long a runner sent to its agent may go unmentioned in
	// its reports: a report can cross the start command on the wire. After
	// two reports the command was lost, so the runner is freed and replaced.
	startGrace = 2 * protocol.ReportEvery
)

// GitHub is the slice of the GitHub App dispatch uses.
type GitHub interface {
	JITConfig(ctx context.Context, scope string, scaleSetID int64, name string) (string, int64, error)
	RemoveRunner(ctx context.Context, scope string, runnerID int64) error
}

// Service implements freelanev1connect.AgentServiceHandler.
type Service struct {
	store  *store.Store
	github GitHub
	// archives is nil when the control plane serves no cache.
	archives *archives.Archives
	// workstations is nil while workstations are off.
	workstations *store.Workstations
	// devicePage is the dashboard page that approves device logins.
	devicePage string
	now        func() time.Time
	logger     *slog.Logger
	// ping is how often Connect pings, so proxies keep the stream open.
	ping time.Duration
}

var _ freelanev1connect.AgentServiceHandler = (*Service)(nil)

// Config is what a Service needs besides the store and GitHub.
type Config struct {
	// Archives is nil when the control plane serves no cache.
	Archives *archives.Archives
	// Workstations is nil while workstations are off.
	Workstations *store.Workstations
	// PublicURL is the dashboard's address, where owners approve device logins.
	PublicURL string
}

func New(s *store.Store, gh GitHub, cfg Config, now func() time.Time, logger *slog.Logger) *Service {
	return &Service{
		store: s, github: gh, archives: cfg.Archives, workstations: cfg.Workstations, devicePage: strings.TrimSuffix(cfg.PublicURL, "/") + "/device",
		now: now, logger: logger, ping: protocol.ReportEvery,
	}
}

// agent authenticates a call by its bearer credential.
func (s *Service) agent(ctx context.Context, header interface{ Get(string) string }) (store.Agent, error) {
	credential, ok := strings.CutPrefix(header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(credential, token.Agent) {
		return store.Agent{}, connect.NewError(connect.CodeUnauthenticated, errors.New("send the agent credential as a bearer token"))
	}
	agent, err := s.store.AgentByCredential(ctx, token.Hash(credential))
	if errors.Is(err, store.ErrNotFound) {
		return store.Agent{}, connect.NewError(connect.CodeUnauthenticated, errors.New("unknown or revoked agent credential; enroll the agent again"))
	}
	if err != nil {
		return store.Agent{}, s.internal("authenticating agent", err)
	}
	return agent, nil
}

func (s *Service) internal(doing string, err error) error {
	s.logger.Error(doing, "error", err)
	return connect.NewError(connect.CodeInternal, errors.New(doing+" failed"))
}

func (s *Service) Enroll(ctx context.Context, req *connect.Request[freelanev1.EnrollRequest]) (*connect.Response[freelanev1.EnrollResponse], error) {
	credential := token.New(token.Agent)
	// Agents dial the control plane directly, not through the web service,
	// so the peer is the agent or its TLS proxy.
	ip, _, _ := net.SplitHostPort(req.Peer().Addr)
	agent, err := s.store.Enroll(ctx, token.Hash(req.Msg.Token), token.Hash(credential), ip, s.now())
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("the enrollment token is unknown, used or expired; create a new one"))
	case errors.Is(err, store.ErrConflict):
		return nil, connect.NewError(connect.CodeAlreadyExists, err)
	case err != nil:
		return nil, s.internal("enrolling agent", err)
	}
	s.logger.Info("enrolled agent", "agent", agent.Name, "id", agent.ID)
	return connect.NewResponse(&freelanev1.EnrollResponse{AgentId: agent.ID, Name: agent.Name, Credential: credential}), nil
}

// goarch is a processor pools run on.
var goarch = regexp.MustCompile(`^(amd64|arm64)$`)

// Connect records the agent's offer, then starts the runners placed on it and
// removes the ones it no longer needs, until the agent disconnects.
func (s *Service) Connect(ctx context.Context, req *connect.Request[freelanev1.ConnectRequest], stream *connect.ServerStream[freelanev1.ConnectResponse]) error {
	agent, err := s.agent(ctx, req.Header())
	if err != nil {
		return err
	}
	offer := store.Offer{Arch: req.Msg.Arch, Slots: int(req.Msg.Slots), Pools: req.Msg.Pools, Version: req.Msg.Version, Cache: req.Msg.Cache}
	if agent.Owner != "" {
		offer, err = s.workstationOffer(ctx, agent, offer, req.Msg.Platforms)
	} else if len(req.Msg.Platforms) > 0 {
		err = connect.NewError(connect.CodeInvalidArgument, errors.New("only workstations offer platforms; servers name pools"))
	} else {
		err = s.checkOffer(ctx, offer)
	}
	if err != nil {
		return err
	}
	if err := s.store.SaveOffer(ctx, agent.ID, offer, s.now()); err != nil {
		return s.internal("saving agent offer", err)
	}
	s.logger.Info("agent connected", "agent", agent.Name, "pools", offer.Pools, "slots", offer.Slots, "version", offer.Version)
	defer s.logger.Info("agent disconnected", "agent", agent.Name)

	work, stop := s.store.SubscribeAgent(agent.ID)
	defer stop()
	ping := time.NewTicker(s.ping)
	defer ping.Stop()
	// sent remembers removals already sent on this stream; the agent's
	// reports cover any it misses.
	sent := map[string]bool{}
	if err := stream.Send(s.pingMessage()); err != nil {
		return err
	}
	for {
		if err := s.dispatch(ctx, agent, stream, sent); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-work:
		case <-ping.C:
			if err := stream.Send(s.pingMessage()); err != nil {
				return err
			}
		}
	}
}

func (s *Service) pingMessage() *freelanev1.ConnectResponse {
	return &freelanev1.ConnectResponse{Command: &freelanev1.ConnectResponse_Ping{Ping: &freelanev1.Ping{ReportEvery: durationpb.New(protocol.ReportEvery)}}}
}

// checkBasics checks what every agent's offer needs.
func checkBasics(offer store.Offer) error {
	if !goarch.MatchString(offer.Arch) {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("arch must be amd64 or arm64, got %q", offer.Arch))
	}
	if offer.Slots < 1 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("slots must be at least 1"))
	}
	return nil
}

// guestOS are the guests workstations start.
var guestOS = []string{"linux", "macos", "windows"}

var osVersion = regexp.MustCompile(`^[0-9A-Za-z.]{0,16}$`)

// workstationOffer turns a workstation's platforms into its owner's pools,
// creating any the owner lacks.
func (s *Service) workstationOffer(ctx context.Context, agent store.Agent, offer store.Offer, platforms []*freelanev1.Platform) (store.Offer, error) {
	if err := checkBasics(offer); err != nil {
		return offer, err
	}
	invalid := func(format string, args ...any) (store.Offer, error) {
		return offer, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...))
	}
	switch {
	case s.workstations == nil:
		return offer, connect.NewError(connect.CodeFailedPrecondition, errors.New("workstations are off on this control plane; an admin turns them on in the pools file"))
	case len(offer.Pools) > 0:
		return invalid("workstations offer platforms, not pools")
	case offer.Cache:
		return invalid("workstations don't serve the actions cache")
	case len(platforms) == 0:
		return invalid("offer at least one platform")
	}
	var wanted []store.Platform
	for _, p := range platforms {
		switch {
		case !slices.Contains(guestOS, p.Os):
			return invalid("platform os must be linux, macos or windows, got %q", p.Os)
		case !osVersion.MatchString(p.OsVersion):
			return invalid("os_version must be up to 16 letters, digits and dots, got %q", p.OsVersion)
		case p.Slots < 1 || int(p.Slots) > offer.Slots:
			return invalid("%s slots must be from 1 to the agent's %d", p.Os, offer.Slots)
		case slices.ContainsFunc(wanted, func(w store.Platform) bool { return w.OS == p.Os }):
			return invalid("offer each os once, got %s twice", p.Os)
		}
		wanted = append(wanted, store.Platform{OS: p.Os, OSVersion: p.OsVersion, Slots: int(p.Slots)})
	}
	names, err := s.store.EnsureWorkstationPools(ctx, *s.workstations, agent, offer.Arch, wanted)
	if errors.Is(err, store.ErrConflict) {
		return offer, connect.NewError(connect.CodeAlreadyExists, err)
	}
	if err != nil {
		return offer, s.internal("saving workstation pools", err)
	}
	offer.Pools, offer.PoolSlots = names, map[string]int{}
	for i, name := range names {
		offer.PoolSlots[name] = wanted[i].Slots
	}
	return offer, nil
}

func (s *Service) checkOffer(ctx context.Context, offer store.Offer) error {
	if err := checkBasics(offer); err != nil {
		return err
	}
	if len(offer.Pools) == 0 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("name at least one pool to serve"))
	}
	if offer.Cache && s.archives == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("the control plane has no cache bucket; configure FREELANE_CACHE_S3_* on it or turn the agent's cache off"))
	}
	pools, err := s.store.ListPools(ctx)
	if err != nil {
		return s.internal("listing pools", err)
	}
	for _, name := range offer.Pools {
		i := slices.IndexFunc(pools, func(p store.Pool) bool { return p.Name == name })
		if i < 0 {
			return connect.NewError(connect.CodeNotFound, fmt.Errorf("the control plane has no pool %q", name))
		}
		if pools[i].Owner != "" {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("pool %q is %s's workstation pool", name, pools[i].Owner))
		}
		if pools[i].Arch != offer.Arch {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("pool %q runs on %s, this agent on %s", name, pools[i].Arch, offer.Arch))
		}
	}
	return nil
}

// dispatch sends the agent its pending starts and the removals it has not been sent.
func (s *Service) dispatch(ctx context.Context, agent store.Agent, stream *connect.ServerStream[freelanev1.ConnectResponse], sent map[string]bool) error {
	removing, err := s.store.RemovingRunners(ctx, agent.ID)
	if errors.Is(err, store.ErrNotFound) {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("agent revoked"))
	}
	if err != nil {
		return s.internal("listing runners to remove", err)
	}
	for _, name := range removing {
		if sent[name] {
			continue
		}
		if err := stream.Send(&freelanev1.ConnectResponse{Command: &freelanev1.ConnectResponse_Remove{Remove: &freelanev1.RemoveRunner{Name: name}}}); err != nil {
			return err
		}
		sent[name] = true
	}
	for name := range sent {
		if !slices.Contains(removing, name) {
			delete(sent, name)
		}
	}

	pending, err := s.store.ClaimPending(ctx, agent.ID, s.now())
	if err != nil {
		return s.internal("claiming runners to start", err)
	}
	for _, r := range pending {
		start, err := s.startCommand(ctx, r)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			retry, backoffErr := s.store.StartFailed(ctx, r, s.now())
			if backoffErr != nil {
				return s.internal("recording failed registration", errors.Join(err, backoffErr))
			}
			if !retry.IsZero() {
				s.logger.Error("could not register runner; pausing the pool", "runner", r.Name, "agent", agent.Name, "error", err, "until", retry)
			}
			continue
		}
		if err := stream.Send(&freelanev1.ConnectResponse{Command: &freelanev1.ConnectResponse_Start{Start: start}}); err != nil {
			// The agent's next reports won't mention the runner, which frees it.
			return err
		}
		if err := s.store.StartSucceeded(ctx, r.Pool); err != nil {
			return s.internal("clearing the pool's backoff", err)
		}
		s.logger.Info("starting runner", "runner", r.Name, "agent", agent.Name)
	}
	return nil
}

// startCommand registers the runner with GitHub. The JIT config goes
// straight to the agent and is never stored.
func (s *Service) startCommand(ctx context.Context, r store.Runner) (*freelanev1.StartRunner, error) {
	p, err := s.store.PoolForClaim(ctx, r)
	if err != nil {
		return nil, err
	}
	if p.ScaleSetID == 0 {
		return nil, fmt.Errorf("pool %s has no scale set yet", p.Name)
	}
	jit, id, err := s.github.JITConfig(ctx, p.Scope, p.ScaleSetID, r.Name)
	if err != nil {
		return nil, err
	}
	if err := s.store.RegisterRunner(ctx, r, id, s.now()); err != nil {
		// A report or revocation can retire the claim while GitHub answers.
		if removeErr := s.github.RemoveRunner(ctx, p.Scope, id); removeErr != nil {
			s.logger.Warn("could not deregister runner", "runner", r.Name, "error", removeErr)
		}
		return nil, err
	}
	return &freelanev1.StartRunner{
		Name: r.Name, Pool: p.Name, JitConfig: jit, Image: p.Image, NanoCpus: p.NanoCPUs, MemoryBytes: p.MemoryBytes,
		Os: p.OS, Owner: p.Owner,
	}, nil
}

func (s *Service) Report(ctx context.Context, req *connect.Request[freelanev1.ReportRequest]) (*connect.Response[freelanev1.ReportResponse], error) {
	agent, err := s.agent(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	now := s.now()
	away := ""
	if agent.Owner != "" {
		away = awayReasons[req.Msg.Away]
	}
	if err := s.store.TouchAgent(ctx, agent.ID, away, now, store.OfflineAfter); err != nil {
		return nil, s.internal("recording agent report", err)
	}
	report := store.Report{Containers: req.Msg.Runners, Starting: req.Msg.Starting, Failed: req.Msg.Failed}
	result, err := s.store.Reconcile(ctx, agent.ID, report, now, startGrace, StartTimeout)
	if err != nil {
		return nil, s.internal("reconciling runners", err)
	}
	for _, r := range result.Gone {
		s.logger.Info("runner gone", "runner", r.Name, "agent", agent.Name, "state", r.State)
	}
	DeregisterUnused(ctx, s.store, s.github, result.Gone, s.logger)
	return connect.NewResponse(&freelanev1.ReportResponse{Remove: result.Remove}), nil
}

var awayReasons = map[freelanev1.Away]string{
	freelanev1.Away_AWAY_ON_BATTERY: store.AwayOnBattery,
	freelanev1.Away_AWAY_IN_USE:     store.AwayInUse,
}

// DeregisterUnused removes the GitHub registrations of runners that are gone
// without having run a job. Ephemeral runners deregister themselves after a
// job, and removed idle runners were deregistered first. It is best effort: a
// leftover offline registration is clutter, not a fault.
func DeregisterUnused(ctx context.Context, s *store.Store, gh GitHub, gone []store.Runner, logger *slog.Logger) {
	for _, r := range gone {
		if r.GitHubRunnerID == 0 || (r.State != store.RunnerStarting && r.State != store.RunnerIdle) {
			continue
		}
		p, err := s.GetPool(ctx, r.Pool)
		if err == nil {
			err = gh.RemoveRunner(ctx, p.Scope, r.GitHubRunnerID)
		}
		if err != nil {
			logger.Warn("could not deregister runner", "runner", r.Name, "error", err)
		}
	}
}
