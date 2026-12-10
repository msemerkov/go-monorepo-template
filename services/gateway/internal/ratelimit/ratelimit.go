package ratelimit

import (
	"crypto/sha256"
	"sync"
	"time"
)

// Key has a fixed size whatever it was derived from, so a long identifier
// does not grow the limiter's memory.
type Key [sha256.Size]byte

func KeyOf(s string) Key {
	return sha256.Sum256([]byte(s))
}

// Limiter admits at most limit requests per key within a sliding window. It
// lives in process memory and stores one timestamp per admitted request.
type Limiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu        sync.Mutex
	hits      map[Key][]time.Time
	lastSweep time.Time
}

func New(limit int, window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{limit: limit, window: window, now: now, hits: map[Key][]time.Time{}}
}

// Allow records a request under key and reports true, or reports false
// without recording it when key already has limit requests in the window.
func (l *Limiter) Allow(key Key) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	hits := prune(l.hits[key], now.Add(-l.window))
	if len(hits) >= l.limit {
		l.hits[key] = hits
		return false
	}
	l.hits[key] = append(hits, now)
	return true
}

// sweep runs at most once per window and drops expired timestamps and the
// keys left without any, so idle keys do not accumulate.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < l.window {
		return
	}
	l.lastSweep = now
	cutoff := now.Add(-l.window)
	for key, hits := range l.hits {
		if hits = prune(hits, cutoff); len(hits) == 0 {
			delete(l.hits, key)
		} else {
			l.hits[key] = hits
		}
	}
}

func prune(hits []time.Time, cutoff time.Time) []time.Time {
	i := 0
	for i < len(hits) && hits[i].Before(cutoff) {
		i++
	}
	n := copy(hits, hits[i:])
	return hits[:n]
}
