package ratelimit

import (
	"strconv"
	"testing"
	"time"
)

func (l *Limiter) size() (keys, stamps int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, hits := range l.hits {
		stamps += len(hits)
	}
	return len(l.hits), stamps
}

// Memory holds one timestamp per admitted request inside a window, and a key
// idle for longer than its window goes away.
func TestLimiterMemoryIsBounded(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	l := New(3, time.Minute, func() time.Time { return now })

	hot := KeyOf("hot")
	for range 100 {
		l.Allow(hot)
	}
	for i := range 500 {
		l.Allow(KeyOf("idle-" + strconv.Itoa(i)))
	}
	if keys, stamps := l.size(); keys != 501 || stamps != 3+500 {
		t.Fatalf("size = %d keys, %d stamps; want 501 keys and only admitted requests stored", keys, stamps)
	}

	now = now.Add(2*time.Minute + time.Second)
	l.Allow(KeyOf("fresh"))
	if keys, stamps := l.size(); keys != 1 || stamps != 1 {
		t.Errorf("after two idle windows size = %d keys, %d stamps; want only the fresh key", keys, stamps)
	}
}
