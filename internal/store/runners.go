package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// RunnerState is where a runner is in its life.
type RunnerState string

const (
	// RunnerPending is placed on an agent and waits for it to start.
	RunnerPending RunnerState = "pending"
	// RunnerStarting is claimed for registration or awaiting its first report.
	RunnerStarting RunnerState = "starting"
	RunnerIdle     RunnerState = "idle"
	RunnerBusy     RunnerState = "busy"
	// RunnerRemoving must be removed by its agent.
	RunnerRemoving RunnerState = "removing"
)

type Runner struct {
	Name           string
	Pool           string
	AgentID        string
	State          RunnerState
	GitHubRunnerID int64
	JobID          int64
	StateSince     time.Time
}

const runnerColumns = "name, pool, agent_id, state, github_runner_id, job_id, state_since"

func collectRunner(row pgx.CollectableRow) (Runner, error) {
	var r Runner
	var agent uuid.UUID
	err := row.Scan(&r.Name, &r.Pool, &agent, &r.State, &r.GitHubRunnerID, &r.JobID, &r.StateSince)
	r.AgentID = agent.String()
	return r, err
}

func (s *Store) queryRunners(ctx context.Context, q pgx.Tx, where string, args ...any) ([]Runner, error) {
	var rows pgx.Rows
	var err error
	sql := "SELECT " + runnerColumns + " FROM runners " + where
	if q != nil {
		rows, err = q.Query(ctx, sql, args...)
	} else {
		rows, err = s.db.Query(ctx, sql, args...)
	}
	if err != nil {
		return nil, fmt.Errorf("listing runners: %w", err)
	}
	runners, err := pgx.CollectRows(rows, collectRunner)
	if err != nil {
		return nil, fmt.Errorf("listing runners: %w", err)
	}
	return runners, nil
}

func (s *Store) ListRunners(ctx context.Context) ([]Runner, error) {
	return s.queryRunners(ctx, nil, "ORDER BY name")
}

func (s *Store) PoolRunners(ctx context.Context, pool string) ([]Runner, error) {
	return s.queryRunners(ctx, nil, "WHERE pool = $1 ORDER BY name", pool)
}

// Usage counts runners by agent, then by pool, whatever their state.
type Usage map[string]map[string]int

// CountRunners adds up runners by agent and pool.
func CountRunners(runners []Runner) Usage {
	u := Usage{}
	for _, r := range runners {
		if u[r.AgentID] == nil {
			u[r.AgentID] = map[string]int{}
		}
		u[r.AgentID][r.Pool]++
	}
	return u
}

// Agent is how many runners the agent runs in all.
func (u Usage) Agent(id string) int {
	n := 0
	for _, count := range u[id] {
		n += count
	}
	return n
}

// Room is how many more of p's runners agent a can start.
func (u Usage) Room(a Agent, p Pool) int {
	return a.Room(p, u.Agent(a.ID), u[a.ID][p.Name])
}

// PlaceRunner adds a pending runner on its agent. It returns ErrNoRoom if the
// agent no longer serves the pool or takes jobs, or has no free slot for it,
// in all or for the runner's pool.
func (s *Store) PlaceRunner(ctx context.Context, r Runner, now time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		// Locking the agent orders placements by every replica's pools.
		a, err := scanAgent(tx.QueryRow(ctx, "SELECT "+agentColumns+" FROM agents WHERE id = $1 FOR UPDATE", r.AgentID))
		if err == pgx.ErrNoRows {
			return ErrNoRoom
		}
		if err != nil {
			return fmt.Errorf("locking agent: %w", err)
		}
		p := Pool{Name: r.Pool}
		err = tx.QueryRow(ctx, "SELECT arch, owner FROM pools WHERE name = $1", r.Pool).Scan(&p.Arch, &p.Owner)
		if err == pgx.ErrNoRows {
			return ErrNoRoom
		}
		if err != nil {
			return fmt.Errorf("reading pool %s: %w", r.Pool, err)
		}
		if !a.Serves(p, now) {
			return ErrNoRoom
		}
		// Count in a new statement so we see placements committed while waiting.
		var used, inPool int
		if err := tx.QueryRow(ctx, "SELECT count(*), count(*) FILTER (WHERE pool = $2) FROM runners WHERE agent_id = $1",
			r.AgentID, r.Pool).Scan(&used, &inPool); err != nil {
			return fmt.Errorf("counting agent runners: %w", err)
		}
		if a.Room(p, used, inPool) == 0 {
			return ErrNoRoom
		}
		_, err = tx.Exec(ctx, `INSERT INTO runners (name, pool, agent_id, state, state_since) VALUES ($1, $2, $3, 'pending', $4)`,
			r.Name, r.Pool, r.AgentID, now)
		if isUniqueViolation(err) {
			return fmt.Errorf("runner %s: %w", r.Name, ErrConflict)
		}
		if err != nil {
			return fmt.Errorf("placing runner %s: %w", r.Name, err)
		}
		return notify(ctx, tx, fleetTopic, agentTopic(r.AgentID))
	})
}

// ClaimPending moves an agent's pending runners to starting and returns them.
// Only one caller gets each runner, so it is started once.
func (s *Store) ClaimPending(ctx context.Context, agentID string, now time.Time) ([]Runner, error) {
	var runners []Runner
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE runners SET state = 'starting', state_since = $2
			WHERE agent_id = $1 AND state = 'pending'
			RETURNING `+runnerColumns, agentID, now)
		if err != nil {
			return fmt.Errorf("claiming pending runners: %w", err)
		}
		if runners, err = pgx.CollectRows(rows, collectRunner); err != nil {
			return fmt.Errorf("claiming pending runners: %w", err)
		}
		if len(runners) == 0 {
			return nil
		}
		return notify(ctx, tx, fleetTopic)
	})
	return runners, err
}

const unregisteredClaim = `name = $1 AND agent_id = $2 AND state_since = $3
	AND state = 'starting' AND github_runner_id = 0`

// PoolForClaim skips claims retired while earlier registrations were in flight.
func (s *Store) PoolForClaim(ctx context.Context, r Runner) (Pool, error) {
	p, err := scanPool(s.db.QueryRow(ctx, `
		SELECT `+poolColumns+` FROM pools
		WHERE name = (SELECT pool FROM runners WHERE `+unregisteredClaim+")", r.Name, r.AgentID, r.StateSince))
	if err == pgx.ErrNoRows {
		return Pool{}, fmt.Errorf("runner claim %s: %w", r.Name, ErrNotFound)
	}
	if err != nil {
		return Pool{}, fmt.Errorf("reading pool for runner %s: %w", r.Name, err)
	}
	return p, nil
}

// RegisterRunner records GitHub's registration only while the claim still
// belongs to this dispatch. The agent's grace period starts at delivery.
func (s *Store) RegisterRunner(ctx context.Context, r Runner, id int64, now time.Time) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE runners SET github_runner_id = $4, state_since = $5
		WHERE `+unregisteredClaim, r.Name, r.AgentID, r.StateSince, id, now)
	if err != nil {
		return fmt.Errorf("registering runner %s: %w", r.Name, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("runner claim %s: %w", r.Name, ErrNotFound)
	}
	return nil
}

// RemovingRunners names an agent's runners that it must remove.
func (s *Store) RemovingRunners(ctx context.Context, agentID string) ([]string, error) {
	var names []string
	err := s.db.QueryRow(ctx, `
		SELECT ARRAY(SELECT name FROM runners WHERE agent_id = $1 AND state = 'removing' ORDER BY name)
		FROM agents WHERE id = $1`, agentID).Scan(&names)
	if err == pgx.ErrNoRows {
		return nil, fmt.Errorf("agent %s: %w", agentID, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("listing runners to remove: %w", err)
	}
	return names, nil
}

// MarkRemoving moves a runner to removing if it is in state from, and reports
// whether it did.
func (s *Store) MarkRemoving(ctx context.Context, name string, from RunnerState, now time.Time) (bool, error) {
	var agent uuid.UUID
	moved := false
	err := s.tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE runners SET state = 'removing', state_since = $3 WHERE name = $1 AND state = $2
			RETURNING agent_id`, name, from, now).Scan(&agent)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return fmt.Errorf("marking %s for removal: %w", name, err)
		}
		moved = true
		return notify(ctx, tx, fleetTopic, agentTopic(agent.String()))
	})
	return moved, err
}

// Reconciliation is what an agent's report changed.
type Reconciliation struct {
	// Remove names containers the agent must remove.
	Remove []string
	// Gone lists runners whose containers are gone, so the caller can
	// deregister the ones that never ran a job.
	Gone []Runner
}

// Report is what an agent says it has.
type Report struct {
	// Containers names every runner container, running or not.
	Containers []string
	// Starting names runners the agent is still starting, such as while it
	// pulls their image.
	Starting []string
	// Failed names runners the agent could not start.
	Failed []string
}

func runnerNames(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}

// Reconcile compares an agent's report with its runners' rows. A starting
// runner counts as gone once the agent reports it failed, once the agent no
// longer mentions it after grace (its start command was lost), or once it has
// been starting for startTimeout.
func (s *Store) Reconcile(ctx context.Context, agentID string, report Report, now time.Time, grace, startTimeout time.Duration) (Reconciliation, error) {
	containers := runnerNames(report.Containers)
	starting := runnerNames(report.Starting)
	failed := runnerNames(report.Failed)
	var result Reconciliation
	err := s.tx(ctx, func(tx pgx.Tx) error {
		runners, err := s.queryRunners(ctx, tx, "WHERE agent_id = $1 FOR UPDATE", agentID)
		if err != nil {
			return err
		}
		var idle, gone []string
		for _, r := range runners {
			present := containers[r.Name]
			delete(containers, r.Name)
			age := now.Sub(r.StateSince)
			switch {
			case r.State == RunnerRemoving && present:
				result.Remove = append(result.Remove, r.Name)
			case r.State == RunnerStarting && present:
				idle = append(idle, r.Name)
			case present, r.State == RunnerPending,
				r.State == RunnerStarting && !failed[r.Name] && age < startTimeout && (starting[r.Name] || age < grace):
			default:
				gone = append(gone, r.Name)
				result.Gone = append(result.Gone, r)
			}
		}
		for name := range containers {
			result.Remove = append(result.Remove, name)
		}
		if len(idle) == 0 && len(gone) == 0 {
			return nil
		}
		if len(idle) > 0 {
			if _, err := tx.Exec(ctx, "UPDATE runners SET state = 'idle', state_since = $2 WHERE name = ANY($1)", idle, now); err != nil {
				return fmt.Errorf("marking runners idle: %w", err)
			}
		}
		if len(gone) > 0 {
			if _, err := tx.Exec(ctx, "DELETE FROM runners WHERE name = ANY($1)", gone); err != nil {
				return fmt.Errorf("forgetting runners: %w", err)
			}
			if err := closeJobs(ctx, tx, result.Gone, now); err != nil {
				return err
			}
		}
		return notify(ctx, tx, fleetTopic)
	})
	return result, err
}

// closeJobs finishes the open jobs of runners that are gone, as "unknown".
// GitHub normally reports the result first, and a late report still sets it;
// without this, a lost JobCompleted message would keep the job open forever
// and take a slot from the pool.
func closeJobs(ctx context.Context, tx pgx.Tx, gone []Runner, now time.Time) error {
	if len(gone) == 0 {
		return nil
	}
	names := make([]string, len(gone))
	ids := make([]int64, len(gone))
	for i, r := range gone {
		names[i], ids[i] = r.Name, r.JobID
	}
	_, err := tx.Exec(ctx, `
		UPDATE jobs SET finished_at = $3, result = 'unknown'
		WHERE finished_at IS NULL AND (runner = ANY($1) OR id = ANY($2))`, names, ids, now)
	if err != nil {
		return fmt.Errorf("closing jobs of gone runners: %w", err)
	}
	return nil
}

// ForgetOfflineRunners deletes the rows of runners on agents that have been
// silent for longer than after while the control plane was up (since
// upSince), and returns them so the caller can deregister them. Their slots
// would otherwise stay taken while the agent is away. Silence while the
// control plane or its database was down doesn't count: agents couldn't
// report then.
func (s *Store) ForgetOfflineRunners(ctx context.Context, now, upSince time.Time, after time.Duration) ([]Runner, error) {
	var runners []Runner
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			DELETE FROM runners r USING agents a
			WHERE r.agent_id = a.id AND greatest(coalesce(a.last_seen_at, a.created_at), $2) < $1
			RETURNING r.name, r.pool, r.agent_id, r.state, r.github_runner_id, r.job_id, r.state_since`, now.Add(-after), upSince)
		if err != nil {
			return fmt.Errorf("forgetting runners of offline agents: %w", err)
		}
		if runners, err = pgx.CollectRows(rows, collectRunner); err != nil {
			return fmt.Errorf("forgetting runners of offline agents: %w", err)
		}
		if len(runners) == 0 {
			return nil
		}
		if err := closeJobs(ctx, tx, runners, now); err != nil {
			return err
		}
		return notify(ctx, tx, fleetTopic)
	})
	return runners, err
}
