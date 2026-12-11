package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Job is one GitHub Actions job a pool was asked to run. Zero times are unknown.
type Job struct {
	// ID is GitHub's runner request ID.
	ID         int64
	Pool       string
	Repository string
	Workflow   string
	Name       string
	RunID      int64
	// GitHubJobID is GitHub's own ID of the job, which its runtime token names.
	GitHubJobID string
	Event       string
	Runner      string
	AgentID     string
	QueuedAt    time.Time
	AssignedAt  time.Time
	StartedAt   time.Time
	FinishedAt  time.Time
	Result      string
}

const jobColumns = "id, pool, repository, workflow, name, run_id, github_job_id, event, runner, coalesce(agent_id::text, ''), " +
	"coalesce(queued_at, 'epoch'), coalesce(assigned_at, 'epoch'), coalesce(started_at, 'epoch'), coalesce(finished_at, 'epoch'), result"

func collectJob(row pgx.CollectableRow) (Job, error) {
	var j Job
	err := row.Scan(&j.ID, &j.Pool, &j.Repository, &j.Workflow, &j.Name, &j.RunID, &j.GitHubJobID, &j.Event, &j.Runner, &j.AgentID,
		&j.QueuedAt, &j.AssignedAt, &j.StartedAt, &j.FinishedAt, &j.Result)
	for _, t := range []*time.Time{&j.QueuedAt, &j.AssignedAt, &j.StartedAt, &j.FinishedAt} {
		if t.Equal(time.Unix(0, 0)) {
			*t = time.Time{}
		}
	}
	return j, err
}

// nullTime stores the zero time as NULL.
func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// RecordJob saves what GitHub said about a job. Messages can repeat or come
// out of order, so known fields are never cleared. Once the job has a runner,
// that runner turns busy, and once it finished, the runner is removed.
func (s *Store) RecordJob(ctx context.Context, j Job, now time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var agent *uuid.UUID
		if j.Runner != "" {
			var id uuid.UUID
			err := tx.QueryRow(ctx, "SELECT agent_id FROM runners WHERE name = $1", j.Runner).Scan(&id)
			if err != nil && err != pgx.ErrNoRows {
				return fmt.Errorf("finding runner %s: %w", j.Runner, err)
			}
			if err == nil {
				agent = &id
			}
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO jobs (id, pool, repository, workflow, name, run_id, event, runner, agent_id,
				queued_at, assigned_at, started_at, finished_at, result, github_job_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			ON CONFLICT (id) DO UPDATE SET
				github_job_id = CASE WHEN EXCLUDED.github_job_id = '' THEN jobs.github_job_id ELSE EXCLUDED.github_job_id END,
				runner = CASE WHEN EXCLUDED.runner = '' THEN jobs.runner ELSE EXCLUDED.runner END,
				agent_id = coalesce(jobs.agent_id, EXCLUDED.agent_id),
				queued_at = coalesce(jobs.queued_at, EXCLUDED.queued_at),
				assigned_at = coalesce(jobs.assigned_at, EXCLUDED.assigned_at),
				started_at = coalesce(jobs.started_at, EXCLUDED.started_at),
				finished_at = coalesce(jobs.finished_at, EXCLUDED.finished_at),
				result = CASE WHEN EXCLUDED.result = '' THEN jobs.result ELSE EXCLUDED.result END`,
			j.ID, j.Pool, j.Repository, j.Workflow, j.Name, j.RunID, j.Event, j.Runner, agent,
			nullTime(j.QueuedAt), nullTime(j.AssignedAt), nullTime(j.StartedAt), nullTime(j.FinishedAt), j.Result, j.GitHubJobID)
		if err != nil {
			return fmt.Errorf("saving job %d: %w", j.ID, err)
		}
		topics := []string{fleetTopic}
		switch {
		case j.Runner != "" && !j.FinishedAt.IsZero():
			if _, err := tx.Exec(ctx, "UPDATE runners SET state = 'removing', state_since = $2 WHERE name = $1", j.Runner, now); err != nil {
				return fmt.Errorf("removing runner %s after its job: %w", j.Runner, err)
			}
			if agent != nil {
				topics = append(topics, agentTopic(agent.String()))
			}
		case j.Runner != "" && !j.StartedAt.IsZero():
			_, err := tx.Exec(ctx, `
				UPDATE runners SET state = 'busy', job_id = $2, state_since = $3
				WHERE name = $1 AND state IN ('starting', 'idle')`, j.Runner, j.ID, now)
			if err != nil {
				return fmt.Errorf("marking runner %s busy: %w", j.Runner, err)
			}
		}
		return notify(ctx, tx, topics...)
	})
}

// LiveJobs returns every unfinished job, then the most recent finished ones
// up to recent, newest first.
func (s *Store) LiveJobs(ctx context.Context, recent int) ([]Job, error) {
	rows, err := s.db.Query(ctx, `
		(SELECT `+jobColumns+` FROM jobs WHERE finished_at IS NULL ORDER BY id DESC)
		UNION ALL
		(SELECT `+jobColumns+` FROM jobs WHERE finished_at IS NOT NULL ORDER BY finished_at DESC, id DESC LIMIT $1)`, recent)
	if err != nil {
		return nil, fmt.Errorf("listing live jobs: %w", err)
	}
	jobs, err := pgx.CollectRows(rows, collectJob)
	if err != nil {
		return nil, fmt.Errorf("listing live jobs: %w", err)
	}
	return jobs, nil
}

// JobFilter narrows ListJobs. Zero fields match everything.
type JobFilter struct {
	Pool       string
	Repository string
	// BeforeID continues a listing after the job with this ID.
	BeforeID int64
	// ActiveSince keeps unfinished jobs and those finished after it.
	ActiveSince time.Time
	Limit       int
}

// ListJobs returns jobs newest first.
func (s *Store) ListJobs(ctx context.Context, f JobFilter) ([]Job, error) {
	where := []string{"true"}
	var args []any
	add := func(clause string, arg any) {
		args = append(args, arg)
		where = append(where, fmt.Sprintf(clause, len(args)))
	}
	if f.Pool != "" {
		add("pool = $%d", f.Pool)
	}
	if f.Repository != "" {
		add("repository = $%d", f.Repository)
	}
	if f.BeforeID > 0 {
		add("id < $%d", f.BeforeID)
	}
	if !f.ActiveSince.IsZero() {
		add("(finished_at IS NULL OR finished_at > $%d)", f.ActiveSince)
	}
	args = append(args, f.Limit)
	rows, err := s.db.Query(ctx, fmt.Sprintf("SELECT %s FROM jobs WHERE %s ORDER BY id DESC LIMIT $%d",
		jobColumns, strings.Join(where, " AND "), len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("listing jobs: %w", err)
	}
	jobs, err := pgx.CollectRows(rows, collectJob)
	if err != nil {
		return nil, fmt.Errorf("listing jobs: %w", err)
	}
	return jobs, nil
}

func (s *Store) GetJob(ctx context.Context, id int64) (Job, error) {
	rows, err := s.db.Query(ctx, "SELECT "+jobColumns+" FROM jobs WHERE id = $1", id)
	if err != nil {
		return Job{}, fmt.Errorf("reading job %d: %w", id, err)
	}
	job, err := pgx.CollectExactlyOneRow(rows, collectJob)
	if err == pgx.ErrNoRows {
		return Job{}, fmt.Errorf("job %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return Job{}, fmt.Errorf("reading job %d: %w", id, err)
	}
	return job, nil
}

// RunnerJob returns the job a runner on agentID is running. ErrNotFound
// means the runner is unknown, on another agent, or its job has not started.
func (s *Store) RunnerJob(ctx context.Context, agentID, runner string) (Job, error) {
	rows, err := s.db.Query(ctx, "SELECT "+jobColumns+` FROM jobs
		WHERE id = (SELECT job_id FROM runners WHERE name = $1 AND agent_id = $2 AND state = 'busy')`, runner, agentID)
	if err != nil {
		return Job{}, fmt.Errorf("finding job of runner %s: %w", runner, err)
	}
	job, err := pgx.CollectExactlyOneRow(rows, collectJob)
	if err == pgx.ErrNoRows {
		return Job{}, fmt.Errorf("job of runner %s: %w", runner, ErrNotFound)
	}
	if err != nil {
		return Job{}, fmt.Errorf("finding job of runner %s: %w", runner, err)
	}
	return job, nil
}
