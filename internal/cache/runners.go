package cache

import (
	"maps"
	"sync"
)

// Runners maps each runner container's IP address to its name. The agent
// fills it from Docker, so a job can only speak as the runner it runs on; the
// control plane then takes the repository from the job GitHub assigned to
// that runner.
type Runners struct {
	mu     sync.Mutex
	byAddr map[string]string
}

// NewRunners returns an empty table.
func NewRunners() *Runners {
	return &Runners{byAddr: map[string]string{}}
}

// Set replaces the table with byAddr, a map from runner IP to runner name.
func (r *Runners) Set(byAddr map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.byAddr = maps.Clone(byAddr)
}

func (r *Runners) name(addr string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	name, ok := r.byAddr[addr]
	return name, ok
}
