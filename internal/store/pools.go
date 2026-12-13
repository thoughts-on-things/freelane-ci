package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Pool is one runner scale set and how its runners are made.
type Pool struct {
	Name string
	// Scope is the org login or owner/name the scale set registers to.
	Scope         string
	RunnerGroupID int
	Arch          string
	Image         string
	NanoCPUs      int64
	MemoryBytes   int64
	MinRunners    int
	MaxRunners    int
	ScaleSetID    int64
	// StartRetryAt is when runners may be placed again after registrations
	// failed. Zero when they didn't.
	StartRetryAt time.Time
	// Owner is the GitHub login whose workstations run the pool; empty for
	// pools from the pools file.
	Owner string
	// OS is linux, macos or windows; OSVersion the workstation guest's version.
	OS        string
	OSVersion string
}

const poolColumns = "name, scope, runner_group_id, arch, image, nano_cpus, memory_bytes, min_runners, max_runners, scale_set_id, " +
	"coalesce(start_retry_at, 'epoch'), owner, os, os_version"

func scanPool(row pgx.Row) (Pool, error) {
	var p Pool
	err := row.Scan(&p.Name, &p.Scope, &p.RunnerGroupID, &p.Arch, &p.Image, &p.NanoCPUs, &p.MemoryBytes, &p.MinRunners, &p.MaxRunners,
		&p.ScaleSetID, &p.StartRetryAt, &p.Owner, &p.OS, &p.OSVersion)
	p.StartRetryAt = unlessEpoch(p.StartRetryAt)
	return p, err
}

// Backoff of a pool's runner registrations after failures: doubling from
// the first, up to the last.
const (
	firstStartRetry = 5 * time.Second
	maxStartRetry   = 5 * time.Minute
)

// StartFailed releases a failed claim and pauses its pool in one transaction.
// A claim already retired by a report or revocation needs no backoff.
func (s *Store) StartFailed(ctx context.Context, r Runner, now time.Time) (time.Time, error) {
	var retry time.Time
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var pool string
		err := tx.QueryRow(ctx, "DELETE FROM runners WHERE "+unregisteredClaim+" RETURNING pool",
			r.Name, r.AgentID, r.StateSince).Scan(&pool)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return fmt.Errorf("releasing runner %s: %w", r.Name, err)
		}
		var failures int
		if err := tx.QueryRow(ctx, "SELECT start_failures FROM pools WHERE name = $1 FOR UPDATE", pool).Scan(&failures); err != nil {
			return fmt.Errorf("reading failed starts in %s: %w", pool, err)
		}
		wait := min(maxStartRetry, firstStartRetry<<min(failures, 20))
		retry = now.Add(wait)
		if _, err := tx.Exec(ctx, "UPDATE pools SET start_failures = start_failures + 1, start_retry_at = $2 WHERE name = $1", pool, retry); err != nil {
			return fmt.Errorf("recording failed start in %s: %w", pool, err)
		}
		return notify(ctx, tx, fleetTopic)
	})
	return retry, err
}

// StartSucceeded clears a pool's backoff once a registration works.
func (s *Store) StartSucceeded(ctx context.Context, pool string) error {
	_, err := s.db.Exec(ctx, "UPDATE pools SET start_failures = 0, start_retry_at = NULL WHERE name = $1 AND start_failures > 0", pool)
	if err != nil {
		return fmt.Errorf("clearing failed starts in %s: %w", pool, err)
	}
	return nil
}

// SyncPools makes the stored pools match the pools file's, and workstation
// pools follow ws, or go when ws is nil. A pool whose scope or runner group
// changes loses its scale set, so the listener registers a new one. Scale
// sets left behind that way, or by removed pools, are retired for upkeep to
// delete from GitHub. Removing a pool removes its runners' rows.
func (s *Store) SyncPools(ctx context.Context, pools []Pool, ws *Workstations) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO retired_scale_sets (id, scope)
			SELECT old.scale_set_id, old.scope FROM pools old
			LEFT JOIN unnest($1::text[], $2::text[], $3::integer[]) AS new (name, scope, runner_group_id) ON new.name = old.name
			WHERE old.owner = '' AND old.scale_set_id <> 0
				AND (new.name IS NULL OR new.scope <> old.scope OR new.runner_group_id <> old.runner_group_id)
			ON CONFLICT (id) DO NOTHING`, poolField(pools, func(p Pool) string { return p.Name }),
			poolField(pools, func(p Pool) string { return p.Scope }), poolField(pools, func(p Pool) int { return p.RunnerGroupID }))
		if err != nil {
			return fmt.Errorf("retiring scale sets: %w", err)
		}
		names := make([]string, 0, len(pools))
		for _, p := range pools {
			names = append(names, p.Name)
			tag, err := tx.Exec(ctx, `
				INSERT INTO pools (name, scope, runner_group_id, arch, image, nano_cpus, memory_bytes, min_runners, max_runners)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
				ON CONFLICT (name) DO UPDATE SET
					scope = EXCLUDED.scope, runner_group_id = EXCLUDED.runner_group_id, arch = EXCLUDED.arch,
					image = EXCLUDED.image, nano_cpus = EXCLUDED.nano_cpus, memory_bytes = EXCLUDED.memory_bytes,
					min_runners = EXCLUDED.min_runners, max_runners = EXCLUDED.max_runners,
					scale_set_id = CASE
						WHEN pools.scope = EXCLUDED.scope AND pools.runner_group_id = EXCLUDED.runner_group_id THEN pools.scale_set_id
						ELSE 0 END
				WHERE pools.owner = ''`,
				p.Name, p.Scope, p.RunnerGroupID, p.Arch, p.Image, p.NanoCPUs, p.MemoryBytes, p.MinRunners, p.MaxRunners)
			if err != nil {
				return fmt.Errorf("saving pool %s: %w", p.Name, err)
			}
			if tag.RowsAffected() == 0 {
				return fmt.Errorf("pool %s: a workstation's pool has that name: %w", p.Name, ErrConflict)
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM pools WHERE owner = '' AND NOT (name = ANY($1))", names); err != nil {
			return fmt.Errorf("removing old pools: %w", err)
		}
		if err := syncWorkstationPools(ctx, tx, ws); err != nil {
			return err
		}
		return notify(ctx, tx, fleetTopic)
	})
}

// syncWorkstationPools moves workstation pools to ws's settings, or removes
// them when ws is nil.
func syncWorkstationPools(ctx context.Context, tx pgx.Tx, ws *Workstations) error {
	if ws == nil {
		if _, err := tx.Exec(ctx, `
			INSERT INTO retired_scale_sets (id, scope) SELECT scale_set_id, scope FROM pools WHERE owner <> '' AND scale_set_id <> 0
			ON CONFLICT (id) DO NOTHING`); err != nil {
			return fmt.Errorf("retiring workstation scale sets: %w", err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM pools WHERE owner <> ''"); err != nil {
			return fmt.Errorf("removing workstation pools: %w", err)
		}
		return nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO retired_scale_sets (id, scope) SELECT scale_set_id, scope FROM pools
		WHERE owner <> '' AND scale_set_id <> 0 AND (scope <> $1 OR runner_group_id <> $2)
		ON CONFLICT (id) DO NOTHING`, ws.Scope, ws.RunnerGroupID); err != nil {
		return fmt.Errorf("retiring workstation scale sets: %w", err)
	}
	_, err := tx.Exec(ctx, `
		UPDATE pools SET image = $3, max_runners = $4,
			scale_set_id = CASE WHEN scope = $1 AND runner_group_id = $2 THEN scale_set_id ELSE 0 END,
			scope = $1, runner_group_id = $2
		WHERE owner <> ''`, ws.Scope, ws.RunnerGroupID, ws.Image, ws.MaxRunners)
	if err != nil {
		return fmt.Errorf("updating workstation pools: %w", err)
	}
	return nil
}

func poolField[T any](pools []Pool, field func(Pool) T) []T {
	out := make([]T, len(pools))
	for i, p := range pools {
		out[i] = field(p)
	}
	return out
}

// RetiredScaleSet is a scale set no pool uses any more.
type RetiredScaleSet struct {
	ID    int64
	Scope string
}

func (s *Store) RetiredScaleSets(ctx context.Context) ([]RetiredScaleSet, error) {
	rows, err := s.db.Query(ctx, "SELECT id, scope FROM retired_scale_sets ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("listing retired scale sets: %w", err)
	}
	sets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RetiredScaleSet])
	if err != nil {
		return nil, fmt.Errorf("listing retired scale sets: %w", err)
	}
	return sets, nil
}

// ForgetRetiredScaleSet is called once GitHub deleted the scale set.
func (s *Store) ForgetRetiredScaleSet(ctx context.Context, id int64) error {
	if _, err := s.db.Exec(ctx, "DELETE FROM retired_scale_sets WHERE id = $1", id); err != nil {
		return fmt.Errorf("forgetting retired scale set %d: %w", id, err)
	}
	return nil
}

// SetScaleSetID records the scale set a pool's listener registered. A pool
// moved back to an old scope may find its retired scale set again, which then
// stays.
func (s *Store) SetScaleSetID(ctx context.Context, pool string, id int64) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE pools SET scale_set_id = $2 WHERE name = $1", pool, id); err != nil {
			return fmt.Errorf("saving scale set of %s: %w", pool, err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM retired_scale_sets WHERE id = $1", id); err != nil {
			return fmt.Errorf("unretiring scale set %d: %w", id, err)
		}
		return notify(ctx, tx, fleetTopic)
	})
}

func (s *Store) ListPools(ctx context.Context) ([]Pool, error) {
	rows, err := s.db.Query(ctx, "SELECT "+poolColumns+" FROM pools ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("listing pools: %w", err)
	}
	pools, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Pool, error) { return scanPool(row) })
	if err != nil {
		return nil, fmt.Errorf("listing pools: %w", err)
	}
	return pools, nil
}

func (s *Store) GetPool(ctx context.Context, name string) (Pool, error) {
	p, err := scanPool(s.db.QueryRow(ctx, "SELECT "+poolColumns+" FROM pools WHERE name = $1", name))
	if err == pgx.ErrNoRows {
		return Pool{}, fmt.Errorf("pool %s: %w", name, ErrNotFound)
	}
	if err != nil {
		return Pool{}, fmt.Errorf("reading pool %s: %w", name, err)
	}
	return p, nil
}
