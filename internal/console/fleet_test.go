package console

import (
	"testing"
	"time"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func state() State {
	return State{
		Pools: []store.Pool{{Name: "pool", Arch: "amd64", MaxRunners: 3}},
		Agents: []store.Agent{
			{ID: "a", Name: "box", Arch: "amd64", Slots: 2, Pools: []string{"pool"}, LastSeenAt: t0},
		},
		Listening: map[string]bool{"pool:pool": true},
		Now:       t0,
	}
}

func waiting(id int64, since time.Time) store.Job {
	return store.Job{ID: id, Pool: "pool", AssignedAt: since}
}

func kinds(problems []*freelanev1.Problem) []freelanev1.Problem_Kind {
	var out []freelanev1.Problem_Kind
	for _, p := range problems {
		out = append(out, p.Kind)
	}
	return out
}

func TestProblems(t *testing.T) {
	cases := map[string]struct {
		change func(*State)
		want   []freelanev1.Problem_Kind
	}{
		"healthy": {func(*State) {}, nil},
		"waiting briefly": {func(s *State) {
			s.Jobs = []store.Job{waiting(1, t0.Add(-time.Minute))}
		}, nil},
		"slow start": {func(s *State) {
			s.Jobs = []store.Job{waiting(1, t0.Add(-5*time.Minute))}
		}, []freelanev1.Problem_Kind{freelanev1.Problem_KIND_SLOW_START}},
		"at capacity": {func(s *State) {
			s.Runners = []store.Runner{{Pool: "pool", AgentID: "a", State: store.RunnerBusy}, {Pool: "pool", AgentID: "b", State: store.RunnerBusy}, {Pool: "pool", AgentID: "b", State: store.RunnerBusy}}
			s.Jobs = []store.Job{waiting(1, t0)}
		}, []freelanev1.Problem_Kind{freelanev1.Problem_KIND_AT_CAPACITY}},
		"no agent with room": {func(s *State) {
			s.Agents[0].LastSeenAt = t0.Add(-time.Hour)
			s.Jobs = []store.Job{waiting(1, t0)}
		}, []freelanev1.Problem_Kind{freelanev1.Problem_KIND_NO_AGENT, freelanev1.Problem_KIND_AGENT_OFFLINE}},
		"not listening": {func(s *State) {
			s.Listening = nil
			s.Jobs = []store.Job{waiting(1, t0)}
		}, []freelanev1.Problem_Kind{freelanev1.Problem_KIND_NOT_LISTENING}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := state()
			c.change(&s)
			got := kinds(s.Problems())
			if len(got) != len(c.want) {
				t.Fatalf("problems = %v, want %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("problems = %v, want %v", got, c.want)
				}
			}
		})
	}
}

func TestNoAgentSaysWhetherAMachineServesThePool(t *testing.T) {
	s := state()
	s.Runners = []store.Runner{{Pool: "other", AgentID: "a", State: store.RunnerBusy}, {Pool: "other", AgentID: "a", State: store.RunnerBusy}}
	s.Jobs = []store.Job{waiting(1, t0)}
	if got := s.Problems()[0].Title; got != "Machines for pool are full" {
		t.Errorf("busy machine: title = %q", got)
	}
	s.Agents = nil
	if got := s.Problems()[0].Title; got != "No machine can run pool jobs" {
		t.Errorf("no machine: title = %q", got)
	}
}

func TestFreeSlots(t *testing.T) {
	cases := map[string]struct {
		change func(*State)
		want   int
	}{
		// max 3, but the one agent runs two.
		"empty pool": {func(*State) {}, 2},
		"idle runner counts as room": {func(s *State) {
			s.Runners = []store.Runner{{Pool: "pool", AgentID: "a", State: store.RunnerIdle}}
		}, 2},
		"busy runner and a waiting job": {func(s *State) {
			s.Runners = []store.Runner{{Pool: "pool", AgentID: "a", State: store.RunnerBusy}}
			s.Jobs = []store.Job{waiting(1, t0)}
		}, 0},
		"another pool fills the agent": {func(s *State) {
			s.Runners = []store.Runner{{Pool: "other", AgentID: "a", State: store.RunnerBusy}, {Pool: "other", AgentID: "a", State: store.RunnerBusy}}
		}, 0},
		"offline agent": {func(s *State) {
			s.Agents[0].LastSeenAt = time.Time{}
		}, 0},
		"capped by max_runners": {func(s *State) {
			s.Agents[0].Slots = 10
		}, 3},
	}
	for name, c := range cases {
		s := state()
		c.change(&s)
		if got := s.FreeSlots(s.Pools[0]); got != c.want {
			t.Errorf("%s: FreeSlots = %d, want %d", name, got, c.want)
		}
	}
}

func TestFleetCarriesEverything(t *testing.T) {
	s := state()
	s.Runners = []store.Runner{{Name: "pool-a", Pool: "pool", AgentID: "a", State: store.RunnerBusy, JobID: 1}}
	s.Jobs = []store.Job{{ID: 1, Pool: "pool", Repository: "my-org/app", StartedAt: t0}, waiting(2, t0)}
	f := s.Fleet()
	if len(f.Pools) != 1 || f.Pools[0].Waiting != 1 || !f.Pools[0].Listening {
		t.Fatalf("pools = %v", f.Pools)
	}
	if len(f.Agents) != 1 || !f.Agents[0].Online || f.Runners[0].State != freelanev1.Runner_STATE_BUSY || len(f.Jobs) != 2 {
		t.Fatalf("fleet = %v", f)
	}
	if f.Jobs[1].StartedAt != nil {
		t.Fatal("an unknown time must be left out, not sent as the epoch")
	}
}
