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

func TestLimiterNonPositiveLimitOrWindowDoesNotStoreKeys(t *testing.T) {
	tests := []struct {
		name   string
		limit  int
		window time.Duration
	}{
		{name: "zero limit", limit: 0, window: time.Minute},
		{name: "negative limit", limit: -1, window: time.Minute},
		{name: "zero window", limit: 5, window: 0},
		{name: "negative window", limit: 5, window: -time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
			l := New(tt.limit, tt.window, func() time.Time { return now })
			for i := range 5 {
				if l.Allow(KeyOf("k-" + strconv.Itoa(i))) {
					t.Fatalf("Allow = true for limit=%d window=%v", tt.limit, tt.window)
				}
			}
			if keys, stamps := l.size(); keys != 0 || stamps != 0 {
				t.Errorf("size = %d keys, %d stamps; want 0 keys, 0 stamps", keys, stamps)
			}
		})
	}
}

func TestLimiterCapacityFailClosedAndOnDemandSweep(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	l := New(2, time.Minute, func() time.Time { return now })
	if l.maxKeys != defaultMaxKeys || defaultMaxKeys != 65536 {
		t.Fatalf("maxKeys = %d (defaultMaxKeys=%d), want 65536", l.maxKeys, defaultMaxKeys)
	}
	l.maxKeys = 3

	k1, k2, k3, k4 := KeyOf("k1"), KeyOf("k2"), KeyOf("k3"), KeyOf("k4")
	// k1 at t0 (2 hits, saturated); advance 1m and add k2, k3 at t0+1m so lastSweep is fresh.
	for range 2 {
		if !l.Allow(k1) {
			t.Fatal("k1 initial hits refused")
		}
	}
	now = now.Add(time.Minute)
	if !l.Allow(k2) || !l.Allow(k3) {
		t.Fatal("k2/k3 initial hits refused")
	}
	if keys, _ := l.size(); keys != 3 {
		t.Fatalf("keys = %d, want 3", keys)
	}

	// At capacity with all 3 keys active: 4th unseen key must fail closed without evicting k1..k3.
	if l.Allow(k4) {
		t.Error("4th unseen key admitted at capacity")
	}
	if keys, _ := l.size(); keys != 3 {
		t.Errorf("keys = %d after fail-closed refusal, want 3", keys)
	}
	if l.Allow(k1) {
		t.Error("k1 hit count was evicted when 4th key arrived")
	}
	if !l.Allow(k2) || l.Allow(k2) {
		t.Error("k2 did not retain its prior 1 hit out of limit 2")
	}
	if !l.Allow(k3) || l.Allow(k3) {
		t.Error("k3 did not retain its prior 1 hit out of limit 2")
	}

	// Advance 1s: now.Sub(lastSweep) < window, so only an on-demand sweep reclaims expired k1.
	now = now.Add(time.Second)
	if !l.Allow(k4) {
		t.Error("4th key refused even though k1 expired and on-demand sweep should reclaim it")
	}
	if keys, _ := l.size(); keys != 3 {
		t.Errorf("keys = %d after on-demand sweep and k4 admission, want 3", keys)
	}
}

func TestLimiterSweepShrinksPeakMap(t *testing.T) {
	if shrinkMinPeak != 1024 {
		t.Fatalf("shrinkMinPeak = %d, want 1024", shrinkMinPeak)
	}

	t.Run("drops to zero resets peak", func(t *testing.T) {
		now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
		l := New(1, time.Minute, func() time.Time { return now })
		for i := range shrinkMinPeak {
			if !l.Allow(KeyOf("zero-" + strconv.Itoa(i))) {
				t.Fatalf("key %d refused", i)
			}
		}
		if l.peak < shrinkMinPeak {
			t.Fatalf("peak = %d, want >= %d", l.peak, shrinkMinPeak)
		}

		now = now.Add(time.Minute + time.Second)
		l.mu.Lock()
		l.sweep(now)
		keys := len(l.hits)
		peak := l.peak
		l.mu.Unlock()

		if keys != 0 || peak != 0 {
			t.Errorf("after full expiry: keys=%d, peak=%d; want 0, 0", keys, peak)
		}
	})

	t.Run("shrinks to surviving quarter", func(t *testing.T) {
		now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
		l := New(2, time.Minute, func() time.Time { return now })
		for i := range shrinkMinPeak {
			if !l.Allow(KeyOf("keep-" + strconv.Itoa(i))) {
				t.Fatalf("key %d refused", i)
			}
		}
		if l.peak < shrinkMinPeak {
			t.Fatalf("peak = %d, want >= %d", l.peak, shrinkMinPeak)
		}

		// Refresh 100 keys halfway through the window so they survive the next sweep.
		now = now.Add(30 * time.Second)
		for i := range 100 {
			if !l.Allow(KeyOf("keep-" + strconv.Itoa(i))) {
				t.Fatalf("refresh key %d refused", i)
			}
		}

		now = now.Add(31 * time.Second)
		l.mu.Lock()
		l.sweep(now)
		keys := len(l.hits)
		peak := l.peak
		l.mu.Unlock()

		if keys != 100 || peak != 100 {
			t.Errorf("after partial expiry: keys=%d, peak=%d; want 100, 100", keys, peak)
		}
	})
}
