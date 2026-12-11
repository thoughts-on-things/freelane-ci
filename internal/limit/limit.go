// Package limit throttles callers with token buckets kept in memory.
//
// Each control plane replica keeps its own buckets, so behind N replicas a
// caller gets up to N times a rate. The rates are ceilings against floods,
// not quotas, and keeping them in Postgres would add a write to every
// request, refused ones included: the load they exist to shed.
package limit

import (
	"net/netip"
	"sync"
	"time"
)

// Rate allows Burst calls at once, then one more every Every.
type Rate struct {
	Burst int
	Every time.Duration
}

// sweepEvery is how often buckets that have refilled are dropped, so keys
// seen once don't stay in memory.
const sweepEvery = time.Minute

// Limiter is safe for concurrent use. A nil Limiter allows everything.
type Limiter struct {
	rate Rate
	now  func() time.Time

	mu      sync.Mutex
	buckets map[string]*bucket
	swept   time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

func New(rate Rate, now func() time.Time) *Limiter {
	return &Limiter{rate: rate, now: now, buckets: map[string]*bucket{}, swept: now()}
}

// Allow takes a token from key's bucket. When it is empty, Allow returns
// false and how long until the next token.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.swept) >= sweepEvery {
		l.sweep(now)
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: float64(l.rate.Burst), at: now}
		l.buckets[key] = b
	}
	b.tokens = l.refilled(b, now)
	b.at = now
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) * float64(l.rate.Every))
	}
	b.tokens--
	return true, 0
}

func (l *Limiter) refilled(b *bucket, now time.Time) float64 {
	return min(float64(l.rate.Burst), b.tokens+float64(now.Sub(b.at))/float64(l.rate.Every))
}

func (l *Limiter) sweep(now time.Time) {
	for key, b := range l.buckets {
		if l.refilled(b, now) >= float64(l.rate.Burst) {
			delete(l.buckets, key)
		}
	}
	l.swept = now
}

// size is how many keys the limiter tracks.
func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// AddrKey is the key of a client address. IPv6 clients usually hold a whole
// /64, so they share one bucket per /64.
func AddrKey(addr netip.Addr) string {
	addr = addr.Unmap()
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}
