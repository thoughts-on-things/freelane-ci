// Package janitor does the control plane's periodic upkeep. One replica at a
// time runs it, under a lease.
package janitor

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/archives"
	"github.com/thoughts-on-things/freelane-ci/internal/dispatch"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

const (
	lease = "janitor"
	// Every is how often upkeep runs.
	Every = time.Minute
	// ForgetAfter is how long an agent may be offline, while the control
	// plane is up, before its runners' slots are freed and their
	// registrations removed.
	ForgetAfter = 5 * time.Minute
	// UnstartedJobAge is when a job that never started is given up: GitHub
	// cancels jobs queued for a day.
	UnstartedJobAge = 24 * time.Hour
	// CacheMaxAge drops caches nobody restored for a week, as GitHub does.
	CacheMaxAge = 7 * 24 * time.Hour
)

// Config sets what upkeep keeps.
type Config struct {
	// JobRetention is how long finished jobs are kept.
	JobRetention time.Duration
	// Archives is nil when the control plane serves no cache.
	Archives *archives.Archives
	// CacheMaxSize caps the bytes of all archives together.
	CacheMaxSize int64
}

// GitHub is the slice of the GitHub App upkeep uses.
type GitHub interface {
	dispatch.GitHub
	DeleteScaleSet(ctx context.Context, scope string, id int64) error
}

type Janitor struct {
	cfg    Config
	store  *store.Store
	github GitHub
	holder string
	now    func() time.Time
	logger *slog.Logger
}

func New(cfg Config, s *store.Store, gh GitHub, holder string, now func() time.Time, logger *slog.Logger) *Janitor {
	return &Janitor{cfg: cfg, store: s, github: gh, holder: holder, now: now, logger: logger}
}

// Run does upkeep every minute, whenever this replica holds the lease.
func (j *Janitor) Run(ctx context.Context) {
	tick := time.NewTicker(Every)
	defer tick.Stop()
	for {
		got, err := j.store.AcquireLease(ctx, lease, j.holder, 2*Every)
		if err == nil && got {
			err = j.Sweep(ctx)
		}
		if err != nil && ctx.Err() == nil {
			j.logger.Error("upkeep", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Sweep does one round of upkeep. It carries on past failures and returns them all.
func (j *Janitor) Sweep(ctx context.Context) error {
	now := j.now()
	upSince, err := j.store.Heartbeat(ctx, now, 2*Every)
	if err != nil {
		return err
	}
	var errs []error
	gone, err := j.store.ForgetOfflineRunners(ctx, now, upSince, ForgetAfter)
	errs = append(errs, err)
	for _, r := range gone {
		j.logger.Info("forgot runner of offline agent", "runner", r.Name, "agent", r.AgentID)
	}
	dispatch.DeregisterUnused(ctx, j.store, j.github, gone, j.logger)

	pruned, err := j.store.PruneWorkstationPools(ctx)
	errs = append(errs, err)
	for _, p := range pruned {
		j.logger.Info("removed workstation pool no machine offers", "pool", p)
	}
	errs = append(errs,
		j.store.ExpireUnstartedJobs(ctx, now.Add(-UnstartedJobAge), now),
		j.store.Expire(ctx, now, now.Add(-j.cfg.JobRetention)),
		j.store.DeleteExpiredDeviceLogins(ctx, now),
		j.deleteRetiredScaleSets(ctx))
	if j.cfg.Archives != nil {
		errs = append(errs, j.evictCache(ctx, now))
	}
	return errors.Join(errs...)
}

// deleteRetiredScaleSets deletes the scale sets of removed or moved pools
// from GitHub, so they don't linger in the org's runner settings.
func (j *Janitor) deleteRetiredScaleSets(ctx context.Context) error {
	sets, err := j.store.RetiredScaleSets(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, set := range sets {
		if err := j.github.DeleteScaleSet(ctx, set.Scope, set.ID); err != nil {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, j.store.ForgetRetiredScaleSet(ctx, set.ID))
		j.logger.Info("deleted retired scale set", "scope", set.Scope, "id", set.ID)
	}
	return errors.Join(errs...)
}

// evictCache deletes each archive before its entry, so no entry points at a
// deleted archive for long and no archive outlives its entry.
func (j *Janitor) evictCache(ctx context.Context, now time.Time) error {
	evict, err := j.store.CacheToEvict(ctx, now, protocol.UploadTTL, CacheMaxAge, j.cfg.CacheMaxSize)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range evict {
		if err := j.cfg.Archives.Delete(ctx, e.ID); err != nil {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, j.store.DeleteCacheEntry(ctx, e.ID))
		j.logger.Info("evicted cache", "repo", e.Repository, "key", e.Key, "size", e.SizeBytes)
	}
	return errors.Join(errs...)
}
