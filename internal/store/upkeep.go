package store

import (
	"context"
	"fmt"
	"time"
)

// Heartbeat records that upkeep ran at now and returns since when it has run
// without a gap longer than gap. A longer gap means every replica, or the
// database, was down.
func (s *Store) Heartbeat(ctx context.Context, now time.Time, gap time.Duration) (time.Time, error) {
	var upSince time.Time
	err := s.db.QueryRow(ctx, `
		INSERT INTO upkeep (last_at, up_since) VALUES ($1, $1)
		ON CONFLICT (id) DO UPDATE SET
			up_since = CASE WHEN upkeep.last_at < $2 THEN $1 ELSE upkeep.up_since END,
			last_at = $1
		RETURNING up_since`, now, now.Add(-gap)).Scan(&upSince)
	if err != nil {
		return time.Time{}, fmt.Errorf("recording upkeep: %w", err)
	}
	return upSince, nil
}

// ExpireUnstartedJobs finishes jobs that never started and were queued
// before, as "expired". GitHub cancels jobs queued for a day, and a lost
// message would otherwise keep one waiting forever.
func (s *Store) ExpireUnstartedJobs(ctx context.Context, before, now time.Time) error {
	_, err := s.db.Exec(ctx, `
		UPDATE jobs SET finished_at = $2, result = 'expired'
		WHERE finished_at IS NULL AND started_at IS NULL AND coalesce(queued_at, assigned_at) < $1`, before, now)
	if err != nil {
		return fmt.Errorf("expiring unstarted jobs: %w", err)
	}
	return nil
}
