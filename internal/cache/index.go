package cache

import (
	"slices"
	"strings"
	"time"
)

// entry is one saved archive. Scope is the git ref that saved it, which
// decides who may restore it.
type entry struct {
	ID       int64     `json:"id"`
	Repo     string    `json:"repo"`
	Scope    string    `json:"scope"`
	Key      string    `json:"key"`
	Version  string    `json:"version"`
	Size     int64     `json:"size"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"last_used"`
}

// index lists every saved archive. It stays small (one line per cache), so
// plain scans beat a database.
type index struct {
	NextID  int64    `json:"next_id"`
	Entries []*entry `json:"entries"`
}

func (ix *index) get(id int64) *entry {
	for _, e := range ix.Entries {
		if e.ID == id {
			return e
		}
	}
	return nil
}

func (ix *index) exact(repo, scope, key, version string) *entry {
	for _, e := range ix.Entries {
		if e.Repo == repo && e.Scope == scope && e.Key == key && e.Version == version {
			return e
		}
	}
	return nil
}

// find matches like GitHub: in each scope in order, an exact hit on key, then
// the newest entry starting with key, then with each restore key in order.
// See https://docs.github.com/en/actions/reference/workflows-and-actions/dependency-caching#cache-key-matching.
func (ix *index) find(repo string, scopes []string, key string, restoreKeys []string, version string) *entry {
	prefixes := append([]string{key}, restoreKeys...)
	for _, scope := range scopes {
		if e := ix.exact(repo, scope, key, version); e != nil {
			return e
		}
		for _, prefix := range prefixes {
			var newest *entry
			for _, e := range ix.Entries {
				if e.Repo == repo && e.Scope == scope && e.Version == version && strings.HasPrefix(e.Key, prefix) &&
					(newest == nil || e.Created.After(newest.Created)) {
					newest = e
				}
			}
			if newest != nil {
				return newest
			}
		}
	}
	return nil
}

// evict drops entries unused for maxAge, then the least recently used until
// the rest fit in maxSize, and returns what it dropped.
func (ix *index) evict(now time.Time, maxSize int64, maxAge time.Duration) []*entry {
	slices.SortFunc(ix.Entries, func(a, b *entry) int { return b.LastUsed.Compare(a.LastUsed) })
	var kept, dropped []*entry
	var total int64
	for _, e := range ix.Entries {
		total += e.Size
		if total > maxSize || now.Sub(e.LastUsed) > maxAge {
			dropped = append(dropped, e)
			continue
		}
		kept = append(kept, e)
	}
	ix.Entries = kept
	return dropped
}
