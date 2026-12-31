package ratelimit_test

import (
	"testing"
	"time"

	"example.com/acme/services/gateway/internal/ratelimit"
)

func BenchmarkAllow(b *testing.B) {
	now := time.Unix(1700000000, 0).UTC()
	limiter := ratelimit.New(60, time.Minute, func() time.Time { return now })
	key := ratelimit.KeyOf("192.0.2.1")
	for b.Loop() {
		now = now.Add(2 * time.Second)
		if !limiter.Allow(key) {
			b.Fatal("request denied")
		}
	}
}
