package store_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
	"github.com/thoughts-on-things/freelane-ci/internal/store/storetest"
)

var ws = store.Workstations{Scope: "my-org", RunnerGroupID: 1, MaxRunners: 4, Image: "runner:1"}

func TestWorkstationPool(t *testing.T) {
	cases := []struct{ owner, os, version, arch, want string }{
		{"Octocat", "macos", "26", "arm64", "octocat-macos26-arm64"},
		{"octocat", "linux", "24.04", "amd64", "octocat-linux2404-amd64"},
		{"octocat", "windows", "", "amd64", "octocat-windows-amd64"},
	}
	for _, c := range cases {
		if got := store.WorkstationPool(c.owner, c.os, c.version, c.arch); got != c.want {
			t.Errorf("WorkstationPool(%q, %q, %q, %q) = %q, want %q", c.owner, c.os, c.version, c.arch, got, c.want)
		}
	}
	long := strings.Repeat("a", 39)
	other := strings.Repeat("a", 38) + "b"
	first, second := store.WorkstationPool(long, "windows", "11", "arm64"), store.WorkstationPool(other, "windows", "11", "arm64")
	if first == second || !protocol.PoolName.MatchString(first) || !strings.HasSuffix(first, "-windows11-arm64") {
		t.Errorf("long logins: %q and %q, want distinct valid names that keep the platform", first, second)
	}
	managed, plain := store.WorkstationPool("Octo_cat", "linux", "", "amd64"), store.WorkstationPool("octo-cat", "linux", "", "amd64")
	if managed == plain || !protocol.PoolName.MatchString(managed) || !strings.HasPrefix(managed, "octo-cat-") {
		t.Errorf("managed login: %q beside %q, want a distinct valid name", managed, plain)
	}
}

// workstation enrolls a machine owned by owner through a device login.
func workstation(t *testing.T, s *store.Store, owner, host string) store.Agent {
	t.Helper()
	device := []byte("device-" + owner + host)
	code := store.NewUserCode()
	must(t, s.CreateDeviceLogin(ctx, store.DeviceLogin{DeviceHash: device, UserCode: code, Host: host, OS: "darwin", Arch: "arm64", IP: "10.0.0.9", ExpiresAt: t0.Add(15 * time.Minute)}))
	must(t, s.ApproveDeviceLogin(ctx, code, owner, "10.0.0.1", t0))
	agent, pending, err := s.FinishDeviceLogin(ctx, device, []byte("credential-"+owner+host), t0)
	must(t, err)
	if pending {
		t.Fatal("an approved login is still pending")
	}
	return agent
}

func TestDeviceLogin(t *testing.T) {
	s := storetest.New(t)
	device := []byte("device")
	login := store.DeviceLogin{DeviceHash: device, UserCode: "WDJB-MJHT", Host: "Octocats-MacBook.local", OS: "darwin", Arch: "arm64", IP: "10.0.0.9", ExpiresAt: t0.Add(15 * time.Minute)}
	must(t, s.CreateDeviceLogin(ctx, login))
	if err := s.CreateDeviceLogin(ctx, store.DeviceLogin{DeviceHash: []byte("other"), UserCode: "WDJB-MJHT", ExpiresAt: t0.Add(time.Minute)}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a user code twice: %v, want ErrConflict", err)
	}

	if _, pending, err := s.FinishDeviceLogin(ctx, device, []byte("credential"), t0); err != nil || !pending {
		t.Fatalf("before approval: pending = %v, %v; want pending", pending, err)
	}
	got, err := s.PendingDeviceLogin(ctx, "WDJB-MJHT", t0)
	if err != nil || got.Host != login.Host || got.IP != "10.0.0.9" {
		t.Fatalf("PendingDeviceLogin = %+v, %v", got, err)
	}
	must(t, s.ApproveDeviceLogin(ctx, "WDJB-MJHT", "octocat", "10.0.0.1", t0))
	if err := s.ApproveDeviceLogin(ctx, "WDJB-MJHT", "hubot", "10.0.0.2", t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("approving twice: %v, want ErrNotFound, so nobody takes over an approved machine", err)
	}

	agent, pending, err := s.FinishDeviceLogin(ctx, device, []byte("credential"), t0)
	if err != nil || pending || agent.Owner != "octocat" || agent.Name != "octocats-macbook" {
		t.Fatalf("FinishDeviceLogin = %+v, %v, %v; want octocat's octocats-macbook", agent, pending, err)
	}
	if _, _, err := s.FinishDeviceLogin(ctx, device, []byte("again"), t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("finishing twice: %v, want ErrNotFound", err)
	}
	if found, err := s.AgentByCredential(ctx, []byte("credential")); err != nil || found.ID != agent.ID {
		t.Fatalf("AgentByCredential = %+v, %v", found, err)
	}
	events, err := s.ListAuditEvents(ctx, 0, 10)
	must(t, err)
	var actions []string
	for _, e := range events {
		actions = append(actions, e.Action)
	}
	if !slices.Equal(actions, []string{store.AuditAgentEnrolled, store.AuditDeviceApproved}) {
		t.Fatalf("audit = %v", actions)
	}
}

func TestDeviceLoginNamesAndExpiry(t *testing.T) {
	s := storetest.New(t)
	first := workstation(t, s, "octocat", "box")
	second := workstation(t, s, "hubot", "box")
	if first.Name != "box" || second.Name != "box-2" {
		t.Fatalf("names = %q, %q; want box and box-2", first.Name, second.Name)
	}

	must(t, s.CreateDeviceLogin(ctx, store.DeviceLogin{DeviceHash: []byte("late"), UserCode: "BBBB-CCCC", Host: "h", ExpiresAt: t0.Add(time.Minute)}))
	later := t0.Add(2 * time.Minute)
	if _, err := s.PendingDeviceLogin(ctx, "BBBB-CCCC", later); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired login: %v, want ErrNotFound", err)
	}
	if err := s.ApproveDeviceLogin(ctx, "BBBB-CCCC", "octocat", "", later); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("approving an expired login: %v, want ErrNotFound", err)
	}
	must(t, s.DeleteExpiredDeviceLogins(ctx, later))
	if _, err := s.PendingDeviceLogin(ctx, "BBBB-CCCC", t0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("after cleanup: %v, want the login gone", err)
	}
}

func TestNewUserCode(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		code := store.NewUserCode()
		if len(code) != 9 || code[4] != '-' || strings.ContainsAny(code, "AEIOU0123456789") {
			t.Fatalf("code %q, want XXXX-XXXX of consonants", code)
		}
		seen[code] = true
	}
	if len(seen) < 199 {
		t.Fatalf("%d distinct codes of 200", len(seen))
	}
}

func TestWorkstationPools(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("linux")}, &ws))
	mac := workstation(t, s, "octocat", "mac")
	names, err := s.EnsureWorkstationPools(ctx, ws, mac, "arm64", []store.Platform{{OS: "macos", OSVersion: "26", Slots: 2}, {OS: "linux", OSVersion: "24.04", Slots: 2}})
	must(t, err)
	if !slices.Equal(names, []string{"octocat-macos26-arm64", "octocat-linux2404-arm64"}) {
		t.Fatalf("names = %v", names)
	}
	if pruned, err := s.PruneWorkstationPools(ctx); err != nil || len(pruned) != 0 {
		t.Fatalf("pruned = %v, %v; want new pools kept before the machine saves its offer", pruned, err)
	}
	again, err := s.EnsureWorkstationPools(ctx, ws, mac, "arm64", []store.Platform{{OS: "macos", OSVersion: "26"}})
	if err != nil || again[0] != names[0] {
		t.Fatalf("ensuring again = %v, %v; want the same pool", again, err)
	}
	p, err := s.GetPool(ctx, names[0])
	must(t, err)
	if p.Owner != "octocat" || p.OS != "macos" || p.OSVersion != "26" || p.Scope != "my-org" || p.MaxRunners != 4 || p.Image != "runner:1" {
		t.Fatalf("pool = %+v", p)
	}
	if _, err := s.EnsureWorkstationPools(ctx, ws, mac, "amd64", nil); err != nil {
		t.Fatal(err)
	}

	// A pools-file pool keeps its name.
	must(t, s.SyncPools(ctx, []store.Pool{pool("linux"), pool("hubot-linux2404-amd64")}, &ws))
	hubot := workstation(t, s, "hubot", "box")
	if _, err := s.EnsureWorkstationPools(ctx, ws, hubot, "amd64", []store.Platform{{OS: "linux", OSVersion: "24.04"}}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a workstation pool named like a pools-file pool: %v, want ErrConflict", err)
	}

	// Syncing the pools file keeps workstation pools, and moves them to new settings.
	must(t, s.SetScaleSetID(ctx, names[0], 9))
	moved := ws
	moved.Scope = "other-org"
	must(t, s.SyncPools(ctx, []store.Pool{pool("linux")}, &moved))
	if p, err := s.GetPool(ctx, names[0]); err != nil || p.Scope != "other-org" || p.ScaleSetID != 0 {
		t.Fatalf("after moving scope: %+v, %v; want a fresh scale set in other-org", p, err)
	}
	if retired, _ := s.RetiredScaleSets(ctx); len(retired) != 1 || retired[0].ID != 9 {
		t.Fatalf("retired = %+v, want the old scale set", retired)
	}

	// Pools nobody offers go, once no runner uses them.
	must(t, s.SaveOffer(ctx, mac.ID, store.Offer{Arch: "arm64", Slots: 4, Pools: names[:1], PoolSlots: map[string]int{names[0]: 2}}, t0))
	pruned, err := s.PruneWorkstationPools(ctx)
	if err != nil || !slices.Equal(pruned, []string{names[1]}) {
		t.Fatalf("pruned = %v, %v; want only the pool no machine offers", pruned, err)
	}

	// Turning workstations off removes their pools.
	must(t, s.SetScaleSetID(ctx, names[0], 10))
	must(t, s.SyncPools(ctx, []store.Pool{pool("linux")}, nil))
	pools, err := s.ListPools(ctx)
	must(t, err)
	if len(pools) != 1 || pools[0].Name != "linux" {
		t.Fatalf("pools = %+v, want only the pools file's", pools)
	}
}

func TestPlaceRunnerRespectsPoolSlots(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, nil, &ws))
	mac := workstation(t, s, "octocat", "mac")
	names, err := s.EnsureWorkstationPools(ctx, ws, mac, "arm64", []store.Platform{{OS: "macos", OSVersion: "26"}, {OS: "linux", OSVersion: "24.04"}})
	must(t, err)
	must(t, s.SaveOffer(ctx, mac.ID, store.Offer{Arch: "arm64", Slots: 3, Pools: names, PoolSlots: map[string]int{names[0]: 1, names[1]: 3}}, t0))

	must(t, s.PlaceRunner(ctx, store.Runner{Name: "m-1", Pool: names[0], AgentID: mac.ID}, t0))
	if err := s.PlaceRunner(ctx, store.Runner{Name: "m-2", Pool: names[0], AgentID: mac.ID}, t0); !errors.Is(err, store.ErrNoRoom) {
		t.Fatalf("a second macOS guest on a one-guest machine: %v, want ErrNoRoom", err)
	}
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "l-1", Pool: names[1], AgentID: mac.ID}, t0))
	must(t, s.PlaceRunner(ctx, store.Runner{Name: "l-2", Pool: names[1], AgentID: mac.ID}, t0))
	if err := s.PlaceRunner(ctx, store.Runner{Name: "l-3", Pool: names[1], AgentID: mac.ID}, t0); !errors.Is(err, store.ErrNoRoom) {
		t.Fatalf("a fourth runner on a three-slot machine: %v, want ErrNoRoom", err)
	}
}

func TestAwayAndPause(t *testing.T) {
	s := storetest.New(t)
	must(t, s.SyncPools(ctx, []store.Pool{pool("a")}, &ws))
	mac := workstation(t, s, "octocat", "mac")
	server := enroll(t, s, "server", 1, "a")

	must(t, s.TouchAgent(ctx, mac.ID, store.AwayOnBattery, t0, time.Minute))
	until := t0.Add(time.Hour)
	must(t, s.PauseAgent(ctx, mac.ID, until, "octocat", "10.0.0.1", t0))
	agents, err := s.ListAgents(ctx)
	must(t, err)
	got := agents[slices.IndexFunc(agents, func(a store.Agent) bool { return a.ID == mac.ID })]
	if got.Away != store.AwayOnBattery || !got.PausedUntil.Equal(until) || got.Available(t0) {
		t.Fatalf("agent = %+v, want away, paused and unavailable", got)
	}
	must(t, s.PauseAgent(ctx, mac.ID, time.Time{}, "octocat", "", t0))
	must(t, s.TouchAgent(ctx, mac.ID, "", t0, time.Minute))
	agents, err = s.ListAgents(ctx)
	must(t, err)
	got = agents[slices.IndexFunc(agents, func(a store.Agent) bool { return a.ID == mac.ID })]
	if got.Away != "" || !got.PausedUntil.IsZero() || !got.Available(t0) {
		t.Fatalf("agent = %+v, want available again", got)
	}
	if err := s.PauseAgent(ctx, server.ID, until, "admin", "", t0); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("pausing a server: %v, want ErrConflict", err)
	}
}
