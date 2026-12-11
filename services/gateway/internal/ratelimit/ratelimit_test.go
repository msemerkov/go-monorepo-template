package ratelimit_test

import (
	"crypto/sha256"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/acme/services/gateway/internal/ratelimit"
)

// clock is a manual time source shared by the limiter and the test.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock {
	return &clock{now: time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func allowN(l *ratelimit.Limiter, key ratelimit.Key, n int) int {
	allowed := 0
	for range n {
		if l.Allow(key) {
			allowed++
		}
	}
	return allowed
}

func TestKeyOf(t *testing.T) {
	if got, want := ratelimit.KeyOf("user@example.com"), sha256.Sum256([]byte("user@example.com")); got != want {
		t.Errorf("KeyOf = %x, want SHA-256 %x", got, want)
	}
	long := strings.Repeat("x", 64<<10)
	if got, want := ratelimit.KeyOf(long), sha256.Sum256([]byte(long)); got != want {
		t.Errorf("key of a 64 KiB string = %x, want its SHA-256", got)
	}
	if ratelimit.KeyOf("a") == ratelimit.KeyOf("b") {
		t.Error("different strings share a key")
	}
}

func TestLimiterAllowsUpToLimitWithinWindow(t *testing.T) {
	c := newClock()
	l := ratelimit.New(3, time.Minute, c.Now)
	key := ratelimit.KeyOf("203.0.113.7")
	if got := allowN(l, key, 3); got != 3 {
		t.Fatalf("allowed %d of the first 3", got)
	}
	if l.Allow(key) {
		t.Error("4th request within the window was allowed")
	}
	c.Advance(59 * time.Second)
	if l.Allow(key) {
		t.Error("request 59 s later was allowed")
	}
	if !l.Allow(ratelimit.KeyOf("198.51.100.1")) {
		t.Error("another key is limited by the first one")
	}
}

func TestLimiterWindowSlides(t *testing.T) {
	c := newClock()
	l := ratelimit.New(2, time.Minute, c.Now)
	key := ratelimit.KeyOf("k")
	l.Allow(key)
	c.Advance(30 * time.Second)
	l.Allow(key)

	c.Advance(30 * time.Second)
	if l.Allow(key) {
		t.Error("a request exactly one window after the first is still within the window")
	}
	c.Advance(time.Nanosecond)
	if !l.Allow(key) {
		t.Error("the first request did not leave the window")
	}
	if l.Allow(key) {
		t.Error("the second request left the window too early")
	}
	c.Advance(30 * time.Second)
	if !l.Allow(key) {
		t.Error("the second request did not leave the window")
	}
}

// A refused request is not recorded: if it were, the refusal at +30 s would
// keep the key full until +90 s.
func TestLimiterDoesNotRecordRefusals(t *testing.T) {
	c := newClock()
	l := ratelimit.New(2, time.Minute, c.Now)
	key := ratelimit.KeyOf("k")
	if allowN(l, key, 2) != 2 {
		t.Fatal("first two requests refused")
	}
	c.Advance(30 * time.Second)
	if got := allowN(l, key, 50); got != 0 {
		t.Fatalf("allowed %d requests over the limit", got)
	}
	c.Advance(30*time.Second + time.Nanosecond)
	if got := allowN(l, key, 3); got != 2 {
		t.Errorf("after the window allowed %d of 3, want 2", got)
	}
}

func TestLimiterConcurrentCallers(t *testing.T) {
	c := newClock()
	l := ratelimit.New(50, time.Minute, c.Now)
	key := ratelimit.KeyOf("shared")
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			if l.Allow(key) {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	if n := allowed.Load(); n != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", n)
	}
}

func TestNewNilNowDefaultsToTimeNow(t *testing.T) {
	l := ratelimit.New(1, time.Minute, nil)
	key := ratelimit.KeyOf("nil-now")
	if !l.Allow(key) {
		t.Error("first request with nil now was refused")
	}
	if l.Allow(key) {
		t.Error("second request within window with nil now was allowed")
	}
}

func TestLimiterNonPositiveLimitOrWindowAlwaysDenies(t *testing.T) {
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
			c := newClock()
			l := ratelimit.New(tt.limit, tt.window, c.Now)
			key := ratelimit.KeyOf("denied")
			if l.Allow(key) {
				t.Errorf("Allow = true for limit=%d window=%v, want false", tt.limit, tt.window)
			}
			c.Advance(time.Hour)
			if l.Allow(key) {
				t.Errorf("Allow after advance = true for limit=%d window=%v, want false", tt.limit, tt.window)
			}
		})
	}
}
