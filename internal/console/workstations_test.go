package console

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/github/githubtest"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

// workstation makes a machine of owner offering macOS 26, online at t0.
func (f *fixture) workstation(t *testing.T, owner, host string) store.Agent {
	t.Helper()
	ctx := t.Context()
	device := []byte("device-" + host)
	code := store.NewUserCode()
	must(t, f.store.CreateDeviceLogin(ctx, store.DeviceLogin{DeviceHash: device, UserCode: code, Host: host, OS: "darwin", Arch: "arm64", ExpiresAt: t0.Add(time.Minute)}))
	must(t, f.store.ApproveDeviceLogin(ctx, code, owner, "", t0))
	agent, _, err := f.store.FinishDeviceLogin(ctx, device, []byte("credential-"+host), t0)
	must(t, err)
	names, err := f.store.EnsureWorkstationPools(ctx, testWorkstations, owner, "arm64", []store.Platform{{OS: "macos", OSVersion: "26", Slots: 2}})
	must(t, err)
	must(t, f.store.SaveOffer(ctx, agent.ID, store.Offer{Arch: "arm64", Slots: 2, Pools: names, PoolSlots: map[string]int{names[0]: 2}}, t0))
	return agent
}

func TestSessionSaysWhoMayAddWorkstations(t *testing.T) {
	f := newFixture(t)
	viewer, err := f.sessions.GetSession(t.Context(), asViewer(&freelanev1.GetSessionRequest{}))
	must(t, err)
	if !viewer.Msg.AddWorkstations {
		t.Fatal("members may add their own workstations by default")
	}
	setup, err := f.agents.GetAgentSetup(t.Context(), asViewer(&freelanev1.GetAgentSetupRequest{}))
	must(t, err)
	if setup.Msg.ServerUrl != testSetup.URL || !setup.Msg.Workstations {
		t.Fatalf("setup = %+v", setup.Msg)
	}

	f.svc.workstations = &store.Workstations{AdminsOnly: true}
	viewer, err = f.sessions.GetSession(t.Context(), asViewer(&freelanev1.GetSessionRequest{}))
	must(t, err)
	if viewer.Msg.AddWorkstations {
		t.Fatal("enroll: admins keeps members from adding workstations")
	}
	_, err = f.agents.ApproveDeviceLogin(t.Context(), asViewer(&freelanev1.ApproveDeviceLoginRequest{UserCode: "BCDF-GHJK"}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("a member approving with enroll: admins: %v, want PermissionDenied", err)
	}
}

func TestApproveDeviceLogin(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	device := []byte("device")
	must(t, f.store.CreateDeviceLogin(ctx, store.DeviceLogin{DeviceHash: device, UserCode: "WDJB-MJHT", Host: "mona-pc", OS: "windows", Arch: "amd64", IP: "10.0.0.9", ExpiresAt: t0.Add(time.Minute)}))

	got, err := f.agents.GetDeviceLogin(ctx, asViewer(&freelanev1.GetDeviceLoginRequest{UserCode: " wdjbmjht "}))
	must(t, err)
	if got.Msg.Host != "mona-pc" || got.Msg.Os != "windows" || got.Msg.Ip != "10.0.0.9" {
		t.Fatalf("login = %+v", got.Msg)
	}
	_, err = f.agents.ApproveDeviceLogin(ctx, asViewer(&freelanev1.ApproveDeviceLoginRequest{UserCode: "wdjb-mjht"}))
	must(t, err)
	agent, pending, err := f.store.FinishDeviceLogin(ctx, device, []byte("c"), t0)
	if err != nil || pending || agent.Owner != "mona" {
		t.Fatalf("finished = %+v, %v, %v; want mona's workstation", agent, pending, err)
	}
	_, err = f.agents.GetDeviceLogin(ctx, asViewer(&freelanev1.GetDeviceLoginRequest{UserCode: "WDJB-MJHT"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a used code: %v, want NotFound", err)
	}
}

func TestOwnersPauseAndRevokeTheirWorkstations(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	mine := f.workstation(t, "mona", "mona-mac")
	theirs := f.workstation(t, "hubot", "hubot-mac")

	_, err := f.agents.PauseAgent(ctx, asViewer(&freelanev1.PauseAgentRequest{Id: mine.ID, Until: timestamppb.New(t0.Add(time.Hour))}))
	must(t, err)
	if a, _ := f.store.GetAgent(ctx, mine.ID); !a.PausedUntil.Equal(t0.Add(time.Hour)) {
		t.Fatalf("paused until %v", a.PausedUntil)
	}
	_, err = f.agents.PauseAgent(ctx, asViewer(&freelanev1.PauseAgentRequest{Id: theirs.ID, Until: timestamppb.New(t0.Add(time.Hour))}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("pausing someone else's workstation: %v, want PermissionDenied", err)
	}
	_, err = f.agents.RevokeAgent(ctx, asViewer(&freelanev1.RevokeAgentRequest{Id: theirs.ID}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("revoking someone else's workstation: %v, want PermissionDenied", err)
	}
	_, err = f.agents.RevokeAgent(ctx, asViewer(&freelanev1.RevokeAgentRequest{Id: mine.ID}))
	must(t, err)
	// Admins manage anyone's.
	_, err = f.agents.PauseAgent(ctx, connect.NewRequest(&freelanev1.PauseAgentRequest{Id: theirs.ID, Until: timestamppb.New(t0.Add(time.Hour))}))
	must(t, err)
}

// workstations lists the offers a private my-org/app workflow run by actor gets.
func (f *fixture) workstations(t *testing.T, claims map[string]any) ([]*freelanev1.WorkstationOffer, error) {
	t.Helper()
	claim := map[string]any{
		"iss": f.issuer.Server.URL, "aud": "https://ci.example.com", "exp": t0.Add(time.Minute).Unix(),
		"repository": "my-org/app", "repository_owner": "my-org", "repository_visibility": "private", "actor": "Mona",
	}
	for k, v := range claims {
		claim[k] = v
	}
	req := connect.NewRequest(&freelanev1.ListWorkstationsRequest{})
	req.Header().Set("Authorization", "Bearer "+githubtest.Sign(t, githubtest.Kid, f.issuer.Key, claim))
	resp, err := f.capacity.ListWorkstations(t.Context(), req)
	if err != nil {
		return nil, err
	}
	return resp.Msg.Offers, nil
}

func TestListWorkstationsOffersOnlyTheActors(t *testing.T) {
	f := newFixture(t)
	f.workstation(t, "mona", "mona-mac")
	f.workstation(t, "hubot", "hubot-mac")

	offers, err := f.workstations(t, nil)
	must(t, err)
	if len(offers) != 1 || offers[0].Pool != "mona-macos26-arm64" || offers[0].Os != "macos" || offers[0].OsVersion != "26" ||
		offers[0].Arch != "arm64" || offers[0].FreeSlots != 2 {
		t.Fatalf("offers = %+v, want mona's Mac with 2 free slots", offers)
	}
	if offers, err := f.workstations(t, map[string]any{"repository": "evil/app", "repository_owner": "evil"}); err != nil || len(offers) != 0 {
		t.Fatalf("outside the workstations' scope: %v, %v; want none", offers, err)
	}
	if _, err := f.workstations(t, map[string]any{"repository_visibility": "public"}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("public repository: %v, want PermissionDenied", err)
	}
	if offers, err := f.workstations(t, map[string]any{"actor": "octocat"}); err != nil || len(offers) != 0 {
		t.Fatalf("someone without workstations: %v, %v; want none", offers, err)
	}
}

func TestAwayWorkstationsAreNotProblemsUntilJobsWait(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	mac := f.workstation(t, "mona", "mona-mac")
	must(t, f.store.TouchAgent(ctx, mac.ID, store.AwayOnBattery, t0, time.Minute))
	st, err := Read(ctx, f.store, t0.Add(time.Hour))
	must(t, err)
	st.Listening = map[string]bool{"pool:mona-macos26-arm64": true}
	if slices.ContainsFunc(st.Problems(), func(p *freelanev1.Problem) bool { return p.AgentId == mac.ID }) {
		t.Fatal("a workstation that went to sleep is a problem")
	}

	st.Now = t0
	st.Jobs = append(st.Jobs, store.Job{ID: 1, Pool: "mona-macos26-arm64", QueuedAt: t0})
	problems := st.Problems()
	i := slices.IndexFunc(problems, func(p *freelanev1.Problem) bool { return p.Pool == "mona-macos26-arm64" })
	if i < 0 || problems[i].Title != "mona's macOS workstation is away" || !strings.Contains(problems[i].Detail, "on battery") {
		t.Fatalf("problems = %+v, want mona's away Mac with its reason", problems)
	}
	fleet := st.Fleet()
	agent := fleet.Agents[slices.IndexFunc(fleet.Agents, func(a *freelanev1.Agent) bool { return a.Id == mac.ID })]
	if agent.Owner != "mona" || agent.Away != freelanev1.Away_AWAY_ON_BATTERY || agent.Available || agent.PoolSlots["mona-macos26-arm64"] != 2 {
		t.Fatalf("fleet agent = %+v", agent)
	}
}
