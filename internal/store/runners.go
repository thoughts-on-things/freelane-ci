package store

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// RunnerState is where a runner is in its life.
type RunnerState string

const (
	// RunnerPending is placed on an agent and waits for it to start.
	RunnerPending RunnerState = "pending"
	// RunnerStarting was sent to its agent, which has not reported it yet.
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

// RunnersByAgent counts every agent's runners, whatever their pool or state.
func (s *Store) RunnersByAgent(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.Query(ctx, "SELECT agent_id::text, count(*) FROM runners GROUP BY agent_id")
	if err != nil {
		return nil, fmt.Errorf("counting runners: %w", err)
	}
	counts := map[string]int{}
	var id string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error {
		counts[id] = n
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("counting runners: %w", err)
	}
	return counts, nil
}

// PlaceRunner adds a pending runner on its agent, unless that would use more
// slots than the agent has (ErrNoRoom).
func (s *Store) PlaceRunner(ctx context.Context, r Runner, now time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var slots, used int
		// Locking the agent orders placements by every replica's pools.
		err := tx.QueryRow(ctx, "SELECT slots FROM agents WHERE id = $1 FOR UPDATE", r.AgentID).Scan(&slots)
		if err == pgx.ErrNoRows {
			return fmt.Errorf("agent %s: %w", r.AgentID, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("locking agent: %w", err)
		}
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM runners WHERE agent_id = $1", r.AgentID).Scan(&used); err != nil {
			return fmt.Errorf("counting agent runners: %w", err)
		}
		if used >= slots {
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

// SetGitHubRunnerID records the ID GitHub gave a runner's registration.
func (s *Store) SetGitHubRunnerID(ctx context.Context, name string, id int64) error {
	if _, err := s.db.Exec(ctx, "UPDATE runners SET github_runner_id = $2 WHERE name = $1", name, id); err != nil {
		return fmt.Errorf("saving GitHub runner ID of %s: %w", name, err)
	}
	return nil
}

// RemovingRunners names an agent's runners that it must remove.
func (s *Store) RemovingRunners(ctx context.Context, agentID string) ([]string, error) {
	runners, err := s.queryRunners(ctx, nil, "WHERE agent_id = $1 AND state = 'removing' ORDER BY name", agentID)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(runners))
	for i, r := range runners {
		names[i] = r.Name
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

// DeleteRunner forgets a runner whose container never started.
func (s *Store) DeleteRunner(ctx context.Context, name string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM runners WHERE name = $1", name); err != nil {
			return fmt.Errorf("deleting runner %s: %w", name, err)
		}
		return notify(ctx, tx, fleetTopic)
	})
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

// Reconcile compares an agent's report with its runners' rows. A starting
// runner counts as gone once the agent reports it failed, once the agent no
// longer mentions it after grace (its start command was lost), or once it has
// been starting for startTimeout.
func (s *Store) Reconcile(ctx context.Context, agentID string, report Report, now time.Time, grace, startTimeout time.Duration) (Reconciliation, error) {
	var result Reconciliation
	err := s.tx(ctx, func(tx pgx.Tx) error {
		runners, err := s.queryRunners(ctx, tx, "WHERE agent_id = $1 FOR UPDATE", agentID)
		if err != nil {
			return err
		}
		known := map[string]bool{}
		changed := false
		for _, r := range runners {
			known[r.Name] = true
			present := slices.Contains(report.Containers, r.Name)
			starting := now.Sub(r.StateSince) < startTimeout &&
				(slices.Contains(report.Starting, r.Name) || now.Sub(r.StateSince) < grace)
			switch {
			case r.State == RunnerRemoving && present:
				result.Remove = append(result.Remove, r.Name)
			case r.State == RunnerStarting && present:
				if _, err := tx.Exec(ctx, "UPDATE runners SET state = 'idle', state_since = $2 WHERE name = $1", r.Name, now); err != nil {
					return fmt.Errorf("marking %s idle: %w", r.Name, err)
				}
				changed = true
			case present, r.State == RunnerPending,
				r.State == RunnerStarting && starting && !slices.Contains(report.Failed, r.Name):
			default:
				if _, err := tx.Exec(ctx, "DELETE FROM runners WHERE name = $1", r.Name); err != nil {
					return fmt.Errorf("forgetting %s: %w", r.Name, err)
				}
				result.Gone = append(result.Gone, r)
				changed = true
			}
		}
		for _, name := range report.Containers {
			if !known[name] {
				result.Remove = append(result.Remove, name)
			}
		}
		if !changed {
			return nil
		}
		if err := closeJobs(ctx, tx, result.Gone, now); err != nil {
			return err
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
