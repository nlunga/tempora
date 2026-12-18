// Package ratelimit provides an in-memory token-bucket limiter keyed by an
// opaque client key. Memory is bounded: idle buckets are swept, and when the
// table is full new keys are refused (fail closed) rather than growing
// without limit under a flood of distinct clients.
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
}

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
		if len(l.buckets) >= l.max {
			l.sweepLocked(now)
			if len(l.buckets) >= l.max {
				return false, time.Minute
			}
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
