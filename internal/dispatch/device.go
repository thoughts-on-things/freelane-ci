package dispatch

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"time"
	"unicode"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/token"
)

const (
	// DeviceLoginTTL is how long an owner has to approve a new workstation.
	DeviceLoginTTL = 15 * time.Minute
	// devicePoll is how often a waiting workstation asks whether it was approved.
	devicePoll = 5 * time.Second
)

// hostOS are the GOOS values workstation agents are built for.
var hostOS = []string{"darwin", "linux", "windows"}

// StartDeviceLogin begins a workstation's enrollment. Whoever approves the
// user code in the dashboard owns the machine.
func (s *Service) StartDeviceLogin(ctx context.Context, req *connect.Request[freelanev1.StartDeviceLoginRequest]) (*connect.Response[freelanev1.StartDeviceLoginResponse], error) {
	if s.workstations == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("workstations are off on this control plane; an admin turns them on in the pools file"))
	}
	m := req.Msg
	if !slices.Contains(hostOS, m.Os) || (m.Arch != "amd64" && m.Arch != "arm64") || !printable(m.Host) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("send the machine's host name, GOOS (darwin, linux or windows) and GOARCH (amd64 or arm64)"))
	}
	device := token.New(token.Device)
	ip, _, _ := net.SplitHostPort(req.Peer().Addr)
	expires := s.now().Add(DeviceLoginTTL)
	login := store.DeviceLogin{DeviceHash: token.Hash(device), Host: m.Host, OS: m.Os, Arch: m.Arch, IP: ip, ExpiresAt: expires}
	// A clash of user codes is rare; a few tries make one vanishingly so.
	err := store.ErrConflict
	for try := 0; try < 5 && errors.Is(err, store.ErrConflict); try++ {
		login.UserCode = store.NewUserCode()
		err = s.store.CreateDeviceLogin(ctx, login)
	}
	if err != nil {
		return nil, s.internal("starting device login", err)
	}
	return connect.NewResponse(&freelanev1.StartDeviceLoginResponse{
		DeviceCode: device, UserCode: login.UserCode, VerifyUrl: s.devicePage + "?code=" + url.QueryEscape(login.UserCode),
		PollEvery: durationpb.New(devicePoll), ExpiresAt: timestamppb.New(expires),
	}), nil
}

// FinishDeviceLogin gives an approved workstation its credential.
func (s *Service) FinishDeviceLogin(ctx context.Context, req *connect.Request[freelanev1.FinishDeviceLoginRequest]) (*connect.Response[freelanev1.FinishDeviceLoginResponse], error) {
	credential := token.New(token.Agent)
	agent, pending, err := s.store.FinishDeviceLogin(ctx, token.Hash(req.Msg.DeviceCode), token.Hash(credential), s.now())
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("the login expired or was already used; start again with freelane-agent up"))
	case err != nil:
		return nil, s.internal("finishing device login", err)
	case pending:
		return connect.NewResponse(&freelanev1.FinishDeviceLoginResponse{Pending: true}), nil
	}
	s.logger.Info("enrolled workstation", "agent", agent.Name, "owner", agent.Owner, "id", agent.ID)
	return connect.NewResponse(&freelanev1.FinishDeviceLoginResponse{
		AgentId: agent.ID, Name: agent.Name, Credential: credential, Owner: agent.Owner,
	}), nil
}

// SetPause pauses or resumes the calling workstation.
func (s *Service) SetPause(ctx context.Context, req *connect.Request[freelanev1.SetPauseRequest]) (*connect.Response[freelanev1.SetPauseResponse], error) {
	agent, err := s.agent(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	var until time.Time
	if req.Msg.Until != nil {
		if until = req.Msg.Until.AsTime(); !until.After(s.now()) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("pause until a time in the future, or leave it unset to resume"))
		}
	}
	ip, _, _ := net.SplitHostPort(req.Peer().Addr)
	err = s.store.PauseAgent(ctx, agent.ID, until, agent.Name, ip, s.now())
	if errors.Is(err, store.ErrConflict) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only workstations pause; servers stop taking jobs when you stop their agent"))
	}
	if err != nil {
		return nil, s.internal("pausing agent", err)
	}
	return connect.NewResponse(&freelanev1.SetPauseResponse{}), nil
}

// printable reports whether a host name is short, non-empty, printable text.
func printable(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// GetSelf describes the calling agent, for freelane-agent status.
func (s *Service) GetSelf(ctx context.Context, req *connect.Request[freelanev1.GetSelfRequest]) (*connect.Response[freelanev1.GetSelfResponse], error) {
	agent, err := s.agent(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	now := s.now()
	resp := &freelanev1.GetSelfResponse{Name: agent.Name, Owner: agent.Owner, Online: agent.Online(now), Pools: agent.Pools}
	if agent.PausedUntil.After(now) {
		resp.PausedUntil = timestamppb.New(agent.PausedUntil)
	}
	for away, reason := range awayReasons {
		if reason == agent.Away {
			resp.Away = away
		}
	}
	return connect.NewResponse(resp), nil
}
