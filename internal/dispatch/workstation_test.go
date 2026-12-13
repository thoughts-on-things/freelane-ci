package dispatch

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
	"github.com/thoughts-on-things/freelane-ci/internal/token"
)

// login enrolls a workstation of owner through the device login, as
// freelane-agent up does, and returns its agent ID and credential.
func (f *fixture) login(t *testing.T, owner string) (string, string) {
	t.Helper()
	ctx := t.Context()
	start, err := f.client.StartDeviceLogin(ctx, connect.NewRequest(&freelanev1.StartDeviceLoginRequest{Host: "Octocats-MacBook.local", Os: "darwin", Arch: "arm64"}))
	must(t, err)
	m := start.Msg
	if !strings.HasPrefix(m.DeviceCode, token.Device) || m.VerifyUrl != "https://ci.example.com/device" ||
		m.PollEvery.AsDuration() != devicePoll || !m.ExpiresAt.AsTime().Equal(t0.Add(DeviceLoginTTL)) {
		t.Fatalf("started %+v", m)
	}
	waiting, err := f.client.FinishDeviceLogin(ctx, connect.NewRequest(&freelanev1.FinishDeviceLoginRequest{DeviceCode: m.DeviceCode}))
	if err != nil || !waiting.Msg.Pending || waiting.Msg.Credential != "" {
		t.Fatalf("before approval: %+v, %v; want pending", waiting.Msg, err)
	}
	must(t, f.store.ApproveDeviceLogin(ctx, m.UserCode, owner, "", t0))
	done, err := f.client.FinishDeviceLogin(ctx, connect.NewRequest(&freelanev1.FinishDeviceLoginRequest{DeviceCode: m.DeviceCode}))
	must(t, err)
	if done.Msg.Pending || done.Msg.Owner != owner || !strings.HasPrefix(done.Msg.Credential, token.Agent) {
		t.Fatalf("after approval: %+v", done.Msg)
	}
	return done.Msg.AgentId, done.Msg.Credential
}

func TestDeviceLogin(t *testing.T) {
	f := newFixture(t, false)
	_, credential := f.login(t, "octocat")
	if _, err := f.client.Report(t.Context(), withCredential(&freelanev1.ReportRequest{}, credential)); err != nil {
		t.Fatalf("the workstation's credential: %v", err)
	}
	_, err := f.client.FinishDeviceLogin(t.Context(), connect.NewRequest(&freelanev1.FinishDeviceLoginRequest{DeviceCode: token.New(token.Device)}))
	if code(err) != connect.CodePermissionDenied {
		t.Fatalf("unknown device code: %v, want PermissionDenied", err)
	}
	for name, req := range map[string]*freelanev1.StartDeviceLoginRequest{
		"no host":     {Os: "darwin", Arch: "arm64"},
		"unknown os":  {Host: "h", Os: "plan9", Arch: "arm64"},
		"wrong arch":  {Host: "h", Os: "linux", Arch: "386"},
		"control chr": {Host: "h\x00", Os: "linux", Arch: "amd64"},
		"title text":  {Host: "Approve me - IT support", Os: "linux", Arch: "amd64"},
	} {
		if _, err := f.client.StartDeviceLogin(t.Context(), connect.NewRequest(req)); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v, want InvalidArgument", name, err)
		}
	}
}

func TestDeviceLoginNeedsWorkstationsOn(t *testing.T) {
	s := storetest.New(t)
	svc := New(s, &fakeGitHub{}, Config{PublicURL: "https://ci.example.com"}, func() time.Time { return t0 }, slog.New(slog.DiscardHandler))
	server := httptest.NewServer(handlerOf(freelanev1connect.NewAgentServiceHandler(svc)))
	t.Cleanup(server.Close)
	client := freelanev1connect.NewAgentServiceClient(server.Client(), server.URL)
	_, err := client.StartDeviceLogin(t.Context(), connect.NewRequest(&freelanev1.StartDeviceLoginRequest{Host: "h", Os: "linux", Arch: "amd64"}))
	if code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("workstations off: %v, want FailedPrecondition", err)
	}
}

func TestWorkstationConnect(t *testing.T) {
	f := newFixture(t, false)
	agentID, credential := f.login(t, "octocat")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	offer := &freelanev1.ConnectRequest{Arch: "arm64", Slots: 3, Version: "1.0.0", Platforms: []*freelanev1.Platform{
		{Os: "macos", OsVersion: "26", Slots: 2}, {Os: "linux", OsVersion: "24.04", Slots: 3},
	}}
	stream, err := f.client.Connect(ctx, withCredential(offer, credential))
	must(t, err)
	if !stream.Receive() {
		t.Fatalf("stream ended: %v", stream.Err())
	}

	agents, err := f.store.ListAgents(t.Context())
	must(t, err)
	agent := agents[slices.IndexFunc(agents, func(a store.Agent) bool { return a.ID == agentID })]
	mac, linux := "octocat-macos26-arm64", "octocat-linux2404-arm64"
	if !slices.Equal(agent.Pools, []string{mac, linux}) || agent.PoolSlots[mac] != 2 || agent.PoolSlots[linux] != 3 || agent.Owner != "octocat" {
		t.Fatalf("agent = %+v, want octocat's macOS and Linux pools", agent)
	}
	p, err := f.store.GetPool(t.Context(), mac)
	must(t, err)
	if p.Owner != "octocat" || p.OS != "macos" || p.Scope != "my-org" {
		t.Fatalf("pool = %+v", p)
	}

	must(t, f.store.SetScaleSetID(t.Context(), mac, 5))
	must(t, f.store.PlaceRunner(t.Context(), store.Runner{Name: mac + "-abcdefgh", Pool: mac, AgentID: agentID}, t0))
	for stream.Receive() {
		if start := stream.Msg().GetStart(); start != nil {
			if start.Os != "macos" || start.Owner != "octocat" || start.JitConfig == "" {
				t.Fatalf("start = %+v, want a macOS guest for octocat", start)
			}
			return
		}
	}
	t.Fatalf("stream ended: %v", stream.Err())
}

func TestWorkstationOfferChecks(t *testing.T) {
	f := newFixture(t, false)
	_, workstation := f.login(t, "octocat")
	_, server := f.enroll(t, "box")
	mac := []*freelanev1.Platform{{Os: "macos", OsVersion: "26", Slots: 1}}
	cases := map[string]struct {
		credential string
		req        *freelanev1.ConnectRequest
	}{
		"server with platforms":     {server, &freelanev1.ConnectRequest{Arch: "amd64", Slots: 1, Pools: []string{"pool"}, Platforms: mac}},
		"workstation with pools":    {workstation, &freelanev1.ConnectRequest{Arch: "arm64", Slots: 1, Pools: []string{"pool"}, Platforms: mac}},
		"workstation, no platforms": {workstation, &freelanev1.ConnectRequest{Arch: "arm64", Slots: 1}},
		"unknown os":                {workstation, &freelanev1.ConnectRequest{Arch: "arm64", Slots: 1, Platforms: []*freelanev1.Platform{{Os: "beos", Slots: 1}}}},
		"too many guests":           {workstation, &freelanev1.ConnectRequest{Arch: "arm64", Slots: 1, Platforms: []*freelanev1.Platform{{Os: "macos", Slots: 2}}}},
		"one os twice":              {workstation, &freelanev1.ConnectRequest{Arch: "arm64", Slots: 2, Platforms: append(mac, mac...)}},
		"bad version":               {workstation, &freelanev1.ConnectRequest{Arch: "arm64", Slots: 1, Platforms: []*freelanev1.Platform{{Os: "macos", OsVersion: "26; rm", Slots: 1}}}},
		"workstation with cache":    {workstation, &freelanev1.ConnectRequest{Arch: "arm64", Slots: 1, Cache: true, Platforms: mac}},
	}
	for name, c := range cases {
		stream, err := f.client.Connect(t.Context(), withCredential(c.req, c.credential))
		must(t, err)
		for stream.Receive() {
		}
		if got := code(stream.Err()); got != connect.CodeInvalidArgument {
			t.Errorf("%s: %v, want InvalidArgument", name, stream.Err())
		}
	}
}

func TestWorkstationAwayAndPause(t *testing.T) {
	f := newFixture(t, false)
	agentID, credential := f.login(t, "octocat")
	_, server := f.enroll(t, "box")
	ctx := t.Context()

	_, err := f.client.Report(ctx, withCredential(&freelanev1.ReportRequest{Away: freelanev1.Away_AWAY_ON_BATTERY}, credential))
	must(t, err)
	_, err = f.client.SetPause(ctx, withCredential(&freelanev1.SetPauseRequest{Until: timestamppb.New(t0.Add(time.Hour))}, credential))
	must(t, err)
	agent, err := f.store.GetAgent(ctx, agentID)
	must(t, err)
	if agent.Away != store.AwayOnBattery || !agent.PausedUntil.Equal(t0.Add(time.Hour)) {
		t.Fatalf("agent = %+v, want on battery and paused", agent)
	}
	self, err := f.client.GetSelf(ctx, withCredential(&freelanev1.GetSelfRequest{}, credential))
	must(t, err)
	if m := self.Msg; m.Owner != "octocat" || !m.Online || m.Away != freelanev1.Away_AWAY_ON_BATTERY || !m.PausedUntil.AsTime().Equal(t0.Add(time.Hour)) {
		t.Fatalf("self = %+v", m)
	}
	_, err = f.client.SetPause(ctx, withCredential(&freelanev1.SetPauseRequest{}, credential))
	must(t, err)
	if agent, _ = f.store.GetAgent(ctx, agentID); !agent.PausedUntil.IsZero() {
		t.Fatalf("after resuming: paused until %v", agent.PausedUntil)
	}
	_, err = f.client.SetPause(ctx, withCredential(&freelanev1.SetPauseRequest{Until: timestamppb.New(t0)}, credential))
	if code(err) != connect.CodeInvalidArgument {
		t.Fatalf("pausing until now: %v, want InvalidArgument", err)
	}
	_, err = f.client.SetPause(ctx, withCredential(&freelanev1.SetPauseRequest{Until: timestamppb.New(t0.Add(time.Hour))}, server))
	if code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("pausing a server: %v, want FailedPrecondition", err)
	}
	// Servers are never away, whatever they report.
	_, err = f.client.Report(ctx, withCredential(&freelanev1.ReportRequest{Away: freelanev1.Away_AWAY_IN_USE}, server))
	must(t, err)
	agents, err := f.store.ListAgents(ctx)
	must(t, err)
	for _, a := range agents {
		if a.Owner == "" && a.Away != "" {
			t.Fatalf("server %s is away: %q", a.Name, a.Away)
		}
	}
}

// handlerOf drops the path a Connect handler constructor returns.
func handlerOf[T any](_ string, h T) T { return h }
