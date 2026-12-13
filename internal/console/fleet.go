// Package console serves the dashboard's API and the router's capacity read.
// It reads the shared store, so any replica answers the same.
package console

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

// SlowStart is how long a job may wait for a runner, with room in the pool,
// before it is a problem. Image pulls and container starts take seconds.
const SlowStart = 2 * time.Minute

// State is everything the fleet is built from, read at one moment.
type State struct {
	Pools   []store.Pool
	Agents  []store.Agent
	Runners []store.Runner
	// Jobs are the live jobs, then recent finished ones.
	Jobs []store.Job
	// Listening holds the names of leases someone holds.
	Listening map[string]bool
	Now       time.Time
}

func ts(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// timeOf is ts in reverse: an unset timestamp is the zero time.
func timeOf(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

// poolView is what one pool's verdicts need.
type poolView struct {
	active, busy int
	waiting      []store.Job
	// room is how many more runners online agents could start for the pool.
	room int
	// machines counts the online agents serving the pool.
	machines int
}

func (s State) view(p store.Pool) poolView {
	var v poolView
	used := store.CountRunners(s.Runners)
	for _, r := range s.Runners {
		if r.Pool != p.Name || r.State == store.RunnerRemoving {
			continue
		}
		v.active++
		if r.State == store.RunnerBusy {
			v.busy++
		}
	}
	for _, a := range s.Agents {
		if a.Serves(p, s.Now) {
			v.machines++
			v.room += used.Room(a, p)
		}
	}
	for _, j := range s.Jobs {
		if j.Pool == p.Name && j.StartedAt.IsZero() && j.FinishedAt.IsZero() {
			v.waiting = append(v.waiting, j)
		}
	}
	return v
}

// FreeSlots is how many more jobs a pool can start now: the runners it may
// still have, within what online agents can run, less the jobs it is running
// or already owes a runner.
func (s State) FreeSlots(p store.Pool) int {
	v := s.view(p)
	possible := min(p.MaxRunners, v.active+v.room)
	return max(0, possible-v.busy-len(v.waiting))
}

// Problems lists what needs a person, each with its cause.
func (s State) Problems() []*freelanev1.Problem {
	var problems []*freelanev1.Problem
	for _, p := range s.Pools {
		v := s.view(p)
		if !s.Listening["pool:"+p.Name] {
			problems = append(problems, &freelanev1.Problem{
				Kind: freelanev1.Problem_KIND_NOT_LISTENING, Pool: p.Name,
				Title:  fmt.Sprintf("GitHub isn't sending %s jobs", p.Name),
				Detail: "No control plane replica holds this label's scale set, so its jobs aren't picked up. The control plane's logs say why, usually a GitHub App permission or network error.",
			})
			continue
		}
		if len(v.waiting) == 0 {
			continue
		}
		oldest := slices.MinFunc(v.waiting, func(a, b store.Job) int { return waitStart(a).Compare(waitStart(b)) })
		since := waitStart(oldest)
		waits := jobs(len(v.waiting))
		switch {
		case p.Owner != "" && v.machines == 0:
			problems = append(problems, &freelanev1.Problem{
				Kind: freelanev1.Problem_KIND_NO_AGENT, Pool: p.Name, Since: ts(since),
				Title:  fmt.Sprintf("%s's %s workstation is away", p.Owner, osName(p.OS)),
				Detail: fmt.Sprintf("%s waiting until it's back: %s. Cancel and re-run to send them elsewhere.", waits, s.whyAway(p)),
			})
		case v.active >= p.MaxRunners:
			problems = append(problems, &freelanev1.Problem{
				Kind: freelanev1.Problem_KIND_AT_CAPACITY, Pool: p.Name, Since: ts(since),
				Title:  fmt.Sprintf("%s is at its limit of %s at once", p.Name, jobs(p.MaxRunners)),
				Detail: fmt.Sprintf("%s waiting. Raise max_runners for %s in pools.yaml to run more at once, with enough machine slots to match.", waits, p.Name),
			})
		case v.machines == 0:
			problems = append(problems, &freelanev1.Problem{
				Kind: freelanev1.Problem_KIND_NO_AGENT, Pool: p.Name, Since: ts(since),
				Title:  fmt.Sprintf("No machine can run %s jobs", p.Name),
				Detail: fmt.Sprintf("%s waiting. Add an %s machine that runs %s jobs, and it starts them as soon as it connects.", waits, p.Arch, p.Name),
			})
		case v.room == 0:
			problems = append(problems, &freelanev1.Problem{
				Kind: freelanev1.Problem_KIND_NO_AGENT, Pool: p.Name, Since: ts(since),
				Title:  fmt.Sprintf("Machines for %s are full", p.Name),
				Detail: fmt.Sprintf("%s waiting for a free slot. Add a machine that runs %s jobs, or give one more slots with FREELANE_SLOTS.", waits, p.Name),
			})
		case s.Now.Sub(since) > SlowStart:
			problems = append(problems, &freelanev1.Problem{
				Kind: freelanev1.Problem_KIND_SLOW_START, Pool: p.Name, JobId: oldest.ID, Since: ts(since),
				Title:  fmt.Sprintf("A %s job is slow to start", p.Name),
				Detail: "It has waited over two minutes although there is room. The machine's agent logs say why, usually an image pull or a Docker error.",
			})
		}
	}
	for _, a := range s.Agents {
		// Workstations sleep and travel; that is no problem.
		if a.Online(s.Now) || a.Owner != "" {
			continue
		}
		title, detail := a.Name+" is offline", "It stopped reporting. Check that the machine is on and freelane-agent is running."
		if a.LastSeenAt.IsZero() {
			title, detail = a.Name+" hasn't connected yet", "Start freelane-agent on it with its enrollment token."
		}
		problems = append(problems, &freelanev1.Problem{
			Kind: freelanev1.Problem_KIND_AGENT_OFFLINE, AgentId: a.ID, Since: ts(cmp.Or(a.LastSeenAt, a.CreatedAt)),
			Title: title, Detail: detail,
		})
	}
	return problems
}

// osName is how people write an OS.
func osName(os string) string {
	switch os {
	case "macos":
		return "macOS"
	case "windows":
		return "Windows"
	}
	return "Linux"
}

// whyAway says why none of a workstation pool's machines take jobs.
func (s State) whyAway(p store.Pool) string {
	reasons := map[string]bool{}
	for _, a := range s.Agents {
		if !strings.EqualFold(a.Owner, p.Owner) || !slices.Contains(a.Pools, p.Name) {
			continue
		}
		switch {
		case !a.Online(s.Now):
			reasons["asleep or offline"] = true
		case s.Now.Before(a.PausedUntil):
			reasons["paused"] = true
		case a.Away == store.AwayOnBattery:
			reasons["on battery"] = true
		case a.Away == store.AwayInUse:
			reasons["in use"] = true
		default:
			reasons["busy with other jobs"] = true
		}
	}
	if len(reasons) == 0 {
		return "no machine offers it any more"
	}
	return strings.Join(slices.Sorted(maps.Keys(reasons)), ", ")
}

func jobs(n int) string {
	if n == 1 {
		return "1 job"
	}
	return fmt.Sprintf("%d jobs", n)
}

func waitStart(j store.Job) time.Time {
	return cmp.Or(j.AssignedAt, j.QueuedAt)
}

// Fleet is the dashboard's view of the state.
func (s State) Fleet() *freelanev1.Fleet {
	f := &freelanev1.Fleet{Problems: s.Problems(), Now: ts(s.Now)}
	for _, p := range s.Pools {
		f.Pools = append(f.Pools, &freelanev1.Pool{
			Name: p.Name, Scope: p.Scope, ScaleSetId: p.ScaleSetID, Arch: p.Arch, Image: p.Image,
			NanoCpus: p.NanoCPUs, MemoryBytes: p.MemoryBytes,
			MinRunners: int32(p.MinRunners), MaxRunners: int32(p.MaxRunners),
			Waiting: int32(len(s.view(p).waiting)), Listening: s.Listening["pool:"+p.Name],
			Owner: p.Owner, Os: p.OS, OsVersion: p.OSVersion,
		})
	}
	for _, a := range s.Agents {
		f.Agents = append(f.Agents, &freelanev1.Agent{
			Id: a.ID, Name: a.Name, Arch: a.Arch, Slots: int32(a.Slots), Pools: a.Pools, Version: a.Version,
			Cache: a.Cache, Online: a.Online(s.Now), LastSeenAt: ts(a.LastSeenAt), CreatedAt: ts(a.CreatedAt),
			Owner: a.Owner, PoolSlots: poolSlots(a.PoolSlots), Away: away[a.Away], PausedUntil: ts(a.PausedUntil),
			Available: a.Available(s.Now),
		})
	}
	for _, r := range s.Runners {
		f.Runners = append(f.Runners, &freelanev1.Runner{
			Name: r.Name, Pool: r.Pool, AgentId: r.AgentID, State: runnerState(r.State), Since: ts(r.StateSince), JobId: r.JobID,
		})
	}
	for _, j := range s.Jobs {
		f.Jobs = append(f.Jobs, Job(j))
	}
	return f
}

var away = map[string]freelanev1.Away{
	store.AwayOnBattery: freelanev1.Away_AWAY_ON_BATTERY,
	store.AwayInUse:     freelanev1.Away_AWAY_IN_USE,
}

func poolSlots(slots map[string]int) map[string]int32 {
	if len(slots) == 0 {
		return nil
	}
	out := make(map[string]int32, len(slots))
	for pool, n := range slots {
		out[pool] = int32(n)
	}
	return out
}

func runnerState(s store.RunnerState) freelanev1.Runner_State {
	return map[store.RunnerState]freelanev1.Runner_State{
		store.RunnerPending:  freelanev1.Runner_STATE_PENDING,
		store.RunnerStarting: freelanev1.Runner_STATE_STARTING,
		store.RunnerIdle:     freelanev1.Runner_STATE_IDLE,
		store.RunnerBusy:     freelanev1.Runner_STATE_BUSY,
		store.RunnerRemoving: freelanev1.Runner_STATE_REMOVING,
	}[s]
}

// Job converts a stored job for the API.
func Job(j store.Job) *freelanev1.Job {
	return &freelanev1.Job{
		Id: j.ID, Pool: j.Pool, Repository: j.Repository, Workflow: j.Workflow, Name: j.Name, RunId: j.RunID,
		Event: j.Event, Runner: j.Runner, AgentId: j.AgentID,
		QueuedAt: ts(j.QueuedAt), AssignedAt: ts(j.AssignedAt), StartedAt: ts(j.StartedAt), FinishedAt: ts(j.FinishedAt),
		Result: j.Result,
	}
}
