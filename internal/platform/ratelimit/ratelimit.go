// Package ratelimit provides an in-memory token-bucket limiter keyed by an
// opaque client key. Memory is bounded: idle buckets are swept, and when the
// table is full new keys are refused (fail closed) rather than growing
// without limit under a flood of distinct clients. Sweeps are throttled so
// a flood of new keys against a full table cannot turn every request into
// a full scan.
//
// Tiered adds a coarser network level (an IPv6 /48 holds 65,536 /64
// "clients"), so a single network can neither exceed a multiple of one
// client's allowance nor fill the table with fresh keys.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter allows `burst` events immediately and refills at `rate` per second.
type Limiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	max     int
	buckets map[string]*bucket
	now     func() time.Time
	// lastSweep throttles full-table scans to one per sweepEvery.
	lastSweep  time.Time
	sweepEvery time.Duration
}

// sweepEvery is the minimum time between table scans.
const sweepEvery = 5 * time.Second

type bucket struct {
	tokens float64
	last   time.Time
}

// New returns a limiter permitting `perPeriod` events per `period` with the
// given burst, tracking at most maxKeys clients.
func New(perPeriod int, period time.Duration, burst, maxKeys int) *Limiter {
	return &Limiter{
		rate:    float64(perPeriod) / period.Seconds(),
		burst:   float64(burst),
		max:     maxKeys,
		buckets: make(map[string]*bucket),
		now:     time.Now,

		sweepEvery: sweepEvery,
	}
}

// Allow consumes one token for key. When it returns false, retryAfter says
// how long until a token is available.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b, found := l.buckets[key]
	if !found {
		// Sweep opportunistically once the table is half full, at most once
		// per sweepEvery, so idle buckets do not pile up until it is full.
		if len(l.buckets) >= l.max/2 && now.Sub(l.lastSweep) >= l.sweepEvery {
			l.sweepLocked(now)
		}
		if len(l.buckets) >= l.max {
			return false, time.Minute
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	return false, wait
}

// sweepLocked removes buckets that have fully refilled (equivalent to new).
func (l *Limiter) sweepLocked(now time.Time) {
	l.lastSweep = now
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.last).Seconds()*l.rate >= l.burst {
			delete(l.buckets, k)
		}
	}
}

// Sweep drops idle buckets; call periodically.
func (l *Limiter) Sweep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked(l.now())
}

// Exhausted reports, without consuming a token, whether key currently has
// no tokens available. Used to block a client after repeated failures.
func (l *Limiter) Exhausted(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		return false
	}
	return min(l.burst, b.tokens+l.now().Sub(b.last).Seconds()*l.rate) < 1
}

// Len returns the number of tracked keys.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// Tiered limits each client and, when a network key is given, the network
// the client belongs to, at factor times the client allowance.
type Tiered struct {
	client, network *Limiter
}

// NewTiered returns a two-level limiter; see New for the parameters.
func NewTiered(perPeriod int, period time.Duration, burst, maxKeys, factor int) *Tiered {
	return &Tiered{
		client:  New(perPeriod, period, burst, maxKeys),
		network: New(perPeriod*factor, period, burst*factor, maxKeys),
	}
}

// Allow consumes a token at the network level (if network is non-empty)
// and then at the client level. A request refused by its network never
// creates a client bucket.
func (t *Tiered) Allow(client, network string) (ok bool, retryAfter time.Duration) {
	if network != "" {
		if ok, retry := t.network.Allow(network); !ok {
			return false, retry
		}
	}
	return t.client.Allow(client)
}

// Exhausted reports whether either level has no tokens left.
func (t *Tiered) Exhausted(client, network string) bool {
	return t.client.Exhausted(client) || (network != "" && t.network.Exhausted(network))
}

// withClock overrides both levels' time source (tests).
func (t *Tiered) withClock(now func() time.Time) {
	t.client.now, t.network.now = now, now
}
