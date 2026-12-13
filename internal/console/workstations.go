package console

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/auth"
	"github.com/thoughts-on-things/freelane-ci/internal/github"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

// mayAddWorkstations reports whether the signed-in user may make their own
// computers workstations. A workstation runs only its owner's jobs, so
// members may unless the pools file keeps it to admins.
func (s *Services) mayAddWorkstations(ctx context.Context) bool {
	return s.workstations != nil && (auth.IsAdmin(ctx) || !s.workstations.AdminsOnly)
}

func (s *Services) requireAddWorkstations(ctx context.Context) error {
	switch {
	case s.workstations == nil:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("workstations are off; an admin turns them on in the pools file"))
	case !s.mayAddWorkstations(ctx):
		return connect.NewError(connect.CodePermissionDenied, errors.New("only admins can add workstations here"))
	}
	return nil
}

// adminOrOwner returns the agent if the signed-in user is an admin or owns it.
func (s *Services) adminOrOwner(ctx context.Context, id string) (store.Agent, error) {
	agent, err := s.store.GetAgent(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Agent{}, connect.NewError(connect.CodeNotFound, errors.New("no such agent"))
	}
	if err != nil {
		return store.Agent{}, s.internal("reading agent", err)
	}
	if !auth.IsAdmin(ctx) && (agent.Owner == "" || !strings.EqualFold(agent.Owner, auth.Login(ctx))) {
		return store.Agent{}, connect.NewError(connect.CodePermissionDenied, errors.New("only admins and the workstation's owner can do this"))
	}
	return agent, nil
}

func (s *Services) GetAgentSetup(_ context.Context, _ *connect.Request[freelanev1.GetAgentSetupRequest]) (*connect.Response[freelanev1.GetAgentSetupResponse], error) {
	return connect.NewResponse(&freelanev1.GetAgentSetupResponse{
		ServerUrl: s.setup.URL, Downloads: s.setup.Installable, Workstations: s.workstations != nil,
	}), nil
}

// userCode reads a user code as people type it: any case, with or without its dash.
func userCode(raw string) string {
	code := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), "-", ""))
	if len(code) != 8 {
		return code
	}
	return code[:4] + "-" + code[4:]
}

var errNoLogin = connect.NewError(connect.CodeNotFound, errors.New("no machine is waiting with that code; it may have expired, so run freelane-agent up again"))

func (s *Services) GetDeviceLogin(ctx context.Context, req *connect.Request[freelanev1.GetDeviceLoginRequest]) (*connect.Response[freelanev1.GetDeviceLoginResponse], error) {
	if err := s.requireAddWorkstations(ctx); err != nil {
		return nil, err
	}
	login, err := s.store.PendingDeviceLogin(ctx, userCode(req.Msg.UserCode), s.now())
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNoLogin
	}
	if err != nil {
		return nil, s.internal("reading device login", err)
	}
	return connect.NewResponse(&freelanev1.GetDeviceLoginResponse{
		Host: login.Host, Os: login.OS, Arch: login.Arch, Ip: login.IP, ExpiresAt: ts(login.ExpiresAt),
	}), nil
}

func (s *Services) ApproveDeviceLogin(ctx context.Context, req *connect.Request[freelanev1.ApproveDeviceLoginRequest]) (*connect.Response[freelanev1.ApproveDeviceLoginResponse], error) {
	if err := s.requireAddWorkstations(ctx); err != nil {
		return nil, err
	}
	err := s.store.ApproveDeviceLogin(ctx, userCode(req.Msg.UserCode), auth.Login(ctx), auth.ClientAddr(ctx), s.now())
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNoLogin
	}
	if err != nil {
		return nil, s.internal("approving device login", err)
	}
	return connect.NewResponse(&freelanev1.ApproveDeviceLoginResponse{}), nil
}

func (s *Services) PauseAgent(ctx context.Context, req *connect.Request[freelanev1.PauseAgentRequest]) (*connect.Response[freelanev1.PauseAgentResponse], error) {
	agent, err := s.adminOrOwner(ctx, req.Msg.Id)
	if err != nil {
		return nil, err
	}
	var until time.Time
	if req.Msg.Until != nil {
		if until = req.Msg.Until.AsTime(); !until.After(s.now()) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("pause until a time in the future, or leave it unset to resume"))
		}
	}
	err = s.store.PauseAgent(ctx, agent.ID, until, auth.Login(ctx), auth.ClientAddr(ctx), s.now())
	if errors.Is(err, store.ErrConflict) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only workstations pause"))
	}
	if err != nil {
		return nil, s.internal("pausing agent", err)
	}
	return connect.NewResponse(&freelanev1.PauseAgentResponse{}), nil
}

// ListWorkstations offers the workflow's actor their own workstations, as
// the router asks before it picks a runner. Nobody else's jobs run on them,
// and public repositories never do. VerifyWorkflow must wrap it.
func (s *Services) ListWorkstations(ctx context.Context, _ *connect.Request[freelanev1.ListWorkstationsRequest]) (*connect.Response[freelanev1.ListWorkstationsResponse], error) {
	workflow, ok := ctx.Value(workflowKey{}).(github.Workflow)
	switch {
	case !ok:
		return nil, connect.NewError(connect.CodeUnauthenticated, errNoToken)
	case workflow.RepositoryVisibility == "public":
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("public repositories never run on workstations"))
	case s.workstations == nil:
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("workstations are off on this control plane"))
	}
	resp := &freelanev1.ListWorkstationsResponse{}
	if workflow.Actor == "" || !serves(s.workstations.Scope, workflow) {
		return connect.NewResponse(resp), nil
	}
	st, err := Read(ctx, s.store, s.now())
	if err != nil {
		return nil, s.internal("reading the fleet", err)
	}
	for _, p := range st.Pools {
		if p.Owner == "" || !strings.EqualFold(p.Owner, workflow.Actor) {
			continue
		}
		resp.Offers = append(resp.Offers, &freelanev1.WorkstationOffer{
			Pool: p.Name, Os: p.OS, Arch: p.Arch, OsVersion: p.OSVersion, FreeSlots: int32(st.FreeSlots(p)),
		})
	}
	return connect.NewResponse(resp), nil
}
