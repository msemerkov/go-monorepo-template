package ratelimit

import (
	"crypto/sha256"
	"maps"
	"sync"
	"time"
)

const (
	defaultMaxKeys = 65536
	shrinkMinPeak  = 1024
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
	limit   int
	window  time.Duration
	now     func() time.Time
	maxKeys int

	mu        sync.Mutex
	hits      map[Key][]time.Time
	peak      int
	lastSweep time.Time
}

func New(limit int, window time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{
		limit:   limit,
		window:  window,
		now:     now,
		maxKeys: defaultMaxKeys,
		hits:    map[Key][]time.Time{},
	}
}

// Allow records a request under key and reports true, or reports false
// without recording it when key already has limit requests in the window.
func (l *Limiter) Allow(key Key) bool {
	if l.limit <= 0 || l.window <= 0 {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	existing, exists := l.hits[key]
	if !exists && l.maxKeys > 0 && len(l.hits) >= l.maxKeys {
		// Fail closed under cardinality pressure after reclaiming expired keys
		// so unseen keys cannot evict active throttled keys.
		l.sweepNow(now)
		if len(l.hits) >= l.maxKeys {
			return false
		}
	}
	hits := prune(existing, now.Add(-l.window))
	if len(hits) >= l.limit {
		if len(hits) > 0 {
			l.hits[key] = hits
		} else if exists {
			delete(l.hits, key)
		}
		return false
	}
	l.hits[key] = append(hits, now)
	l.peak = max(l.peak, len(l.hits))
	return true
}

// sweep runs at most once per window and drops expired timestamps and the
// keys left without any, so idle keys do not accumulate.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < l.window {
		return
	}
	l.sweepNow(now)
}

func (l *Limiter) sweepNow(now time.Time) {
	l.lastSweep = now
	cutoff := now.Add(-l.window)
	for key, hits := range l.hits {
		if hits = prune(hits, cutoff); len(hits) == 0 {
			delete(l.hits, key)
		} else {
			l.hits[key] = hits
		}
	}
	l.shrink()
}

func (l *Limiter) shrink() {
	if len(l.hits) == 0 && l.peak > 0 {
		l.hits = map[Key][]time.Time{}
		l.peak = 0
		return
	}
	if l.peak >= shrinkMinPeak && len(l.hits)*4 <= l.peak {
		fresh := make(map[Key][]time.Time, len(l.hits))
		maps.Copy(fresh, l.hits)
		l.hits = fresh
		l.peak = len(l.hits)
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
