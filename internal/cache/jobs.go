package cache

import (
	"context"
	"maps"
	"sync"
)

// Jobs knows which repository each runner address is running a job for. The
// autoscaler fills it from the scale set's JobStarted messages, which GitHub
// sends, so a job can't claim another repository's caches.
type Jobs struct {
	mu      sync.Mutex
	byAddr  map[string]string
	changed chan struct{}
}

// NewJobs returns an empty table.
func NewJobs() *Jobs {
	return &Jobs{byAddr: map[string]string{}, changed: make(chan struct{})}
}

// Set replaces the table with byAddr, a map from runner IP to "owner/name",
// or to "" for a runner whose job hasn't started.
func (j *Jobs) Set(byAddr map[string]string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.byAddr = maps.Clone(byAddr)
	close(j.changed)
	j.changed = make(chan struct{})
}

// repo returns addr's repository. A job can call the cache before its
// JobStarted message arrives, so repo waits for it until ctx ends.
func (j *Jobs) repo(ctx context.Context, addr string) (string, error) {
	for {
		j.mu.Lock()
		repo := j.byAddr[addr]
		changed := j.changed
		j.mu.Unlock()
		if repo != "" {
			return repo, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

// Runner reports whether addr belongs to a runner, with or without a job.
func (j *Jobs) Runner(addr string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	_, ok := j.byAddr[addr]
	return ok
}
