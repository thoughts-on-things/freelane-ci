package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// CacheEntry is one actions/cache archive. Scope is the git ref that saved it.
type CacheEntry struct {
	ID         int64
	Repository string
	// JobID is the job that saved it.
	JobID      int64
	Scope      string
	Key        string
	Version    string
	SizeBytes  int64
	Committed  bool
	CreatedAt  time.Time
	LastUsedAt time.Time
}

const cacheColumns = "id, repository, job_id, scope, key, version, size_bytes, committed, created_at, last_used_at"

func collectCacheEntry(row pgx.CollectableRow) (CacheEntry, error) {
	var e CacheEntry
	err := row.Scan(&e.ID, &e.Repository, &e.JobID, &e.Scope, &e.Key, &e.Version, &e.SizeBytes, &e.Committed, &e.CreatedAt, &e.LastUsedAt)
	return e, err
}

// ReserveCache starts e's upload for e.JobID. It fails with ErrConflict while
// an entry with the same repository, scope, key and version exists, or is
// being uploaded by a job that is still running. An unfinished upload of a
// job that has ended, such as a canceled one, is taken over under the same
// ID, so its archive, if any, is overwritten rather than orphaned.
func (s *Store) ReserveCache(ctx context.Context, e CacheEntry, now time.Time) (int64, error) {
	var id int64
	err := s.db.QueryRow(ctx, `
		INSERT INTO cache_entries (repository, job_id, scope, key, version, created_at, last_used_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)
		ON CONFLICT (repository, scope, version, key) DO UPDATE SET
			job_id = EXCLUDED.job_id, created_at = EXCLUDED.created_at, last_used_at = EXCLUDED.last_used_at
		WHERE NOT cache_entries.committed
			AND NOT EXISTS (SELECT 1 FROM jobs WHERE jobs.id = cache_entries.job_id AND jobs.finished_at IS NULL)
		RETURNING id`, e.Repository, e.JobID, e.Scope, e.Key, e.Version, now).Scan(&id)
	if err == pgx.ErrNoRows {
		return 0, fmt.Errorf("cache %s: %w", e.Key, ErrConflict)
	}
	if err != nil {
		return 0, fmt.Errorf("reserving cache %s: %w", e.Key, err)
	}
	return id, nil
}

// CommitCache makes an uploaded entry restorable. Only the job that reserved
// it may, and only for the same repository and scope.
func (s *Store) CommitCache(ctx context.Context, id int64, e CacheEntry, now time.Time) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE cache_entries SET committed = true, size_bytes = $5, last_used_at = $6
		WHERE id = $1 AND repository = $2 AND scope = $3 AND job_id = $4 AND NOT committed`,
		id, e.Repository, e.Scope, e.JobID, e.SizeBytes, now)
	if err != nil {
		return fmt.Errorf("committing cache %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("upload %d: %w", id, ErrNotFound)
	}
	return nil
}

// LookupCache matches like GitHub: in each scope in order, an exact hit on
// key, then the newest entry starting with key, then with each restore key.
// See https://docs.github.com/en/actions/reference/workflows-and-actions/dependency-caching#cache-key-matching.
func (s *Store) LookupCache(ctx context.Context, repository string, scopes []string, key string, restoreKeys []string, version string, now time.Time) (CacheEntry, error) {
	prefixes := append([]string{key}, restoreKeys...)
	for _, scope := range scopes {
		rows, err := s.db.Query(ctx, "SELECT "+cacheColumns+` FROM cache_entries
			WHERE committed AND repository = $1 AND scope = $2 AND version = $3 AND key = $4`, repository, scope, version, key)
		if e, found, err := s.used(ctx, rows, err, now); found || err != nil {
			return e, err
		}
		for _, prefix := range prefixes {
			rows, err := s.db.Query(ctx, "SELECT "+cacheColumns+` FROM cache_entries
				WHERE committed AND repository = $1 AND scope = $2 AND version = $3 AND starts_with(key, $4)
				ORDER BY created_at DESC, id DESC LIMIT 1`, repository, scope, version, prefix)
			if e, found, err := s.used(ctx, rows, err, now); found || err != nil {
				return e, err
			}
		}
	}
	return CacheEntry{}, fmt.Errorf("cache %s: %w", key, ErrNotFound)
}

// used reads the first entry of rows, if any, and marks it used at now.
func (s *Store) used(ctx context.Context, rows pgx.Rows, err error, now time.Time) (CacheEntry, bool, error) {
	if err != nil {
		return CacheEntry{}, false, fmt.Errorf("looking up cache: %w", err)
	}
	entries, err := pgx.CollectRows(rows, collectCacheEntry)
	if err != nil {
		return CacheEntry{}, false, fmt.Errorf("looking up cache: %w", err)
	}
	if len(entries) == 0 {
		return CacheEntry{}, false, nil
	}
	e := entries[0]
	if _, err := s.db.Exec(ctx, "UPDATE cache_entries SET last_used_at = $2 WHERE id = $1", e.ID, now); err != nil {
		return CacheEntry{}, false, fmt.Errorf("marking cache %d used: %w", e.ID, err)
	}
	e.LastUsedAt = now
	return e, true, nil
}

// CacheToEvict lists entries to delete: uploads unfinished after uploadTTL,
// archives unused for maxAge, and then the least recently used ones until the
// rest fit in maxSize.
func (s *Store) CacheToEvict(ctx context.Context, now time.Time, uploadTTL, maxAge time.Duration, maxSize int64) ([]CacheEntry, error) {
	rows, err := s.db.Query(ctx, "SELECT "+cacheColumns+` FROM (
			SELECT *, sum(size_bytes) FILTER (WHERE committed) OVER (ORDER BY committed DESC, last_used_at DESC, id DESC) AS total
			FROM cache_entries
		) ranked
		WHERE (NOT committed AND created_at < $1)
			OR (committed AND (last_used_at < $2 OR total > $3))
		ORDER BY id`, now.Add(-uploadTTL), now.Add(-maxAge), maxSize)
	if err != nil {
		return nil, fmt.Errorf("finding caches to evict: %w", err)
	}
	entries, err := pgx.CollectRows(rows, collectCacheEntry)
	if err != nil {
		return nil, fmt.Errorf("finding caches to evict: %w", err)
	}
	return entries, nil
}

func (s *Store) DeleteCacheEntry(ctx context.Context, id int64) error {
	if _, err := s.db.Exec(ctx, "DELETE FROM cache_entries WHERE id = $1", id); err != nil {
		return fmt.Errorf("deleting cache %d: %w", id, err)
	}
	return nil
}

// Expire deletes finished jobs and audit events older than historyBefore, and
// expired sessions and enrollment tokens.
func (s *Store) Expire(ctx context.Context, now, historyBefore time.Time) error {
	for _, q := range []struct {
		sql, what string
		before    time.Time
	}{
		{"DELETE FROM jobs WHERE finished_at < $1", "old jobs", historyBefore},
		{"DELETE FROM audit_events WHERE at < $1", "old audit events", historyBefore},
		{"DELETE FROM sessions WHERE expires_at < $1", "expired sessions", now},
		{"DELETE FROM enrollment_tokens WHERE expires_at < $1", "expired enrollment tokens", now},
	} {
		if _, err := s.db.Exec(ctx, q.sql, q.before); err != nil {
			return fmt.Errorf("deleting %s: %w", q.what, err)
		}
	}
	return nil
}
