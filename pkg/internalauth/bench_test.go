package internalauth_test

import (
	"testing"
	"time"

	"example.com/acme/pkg/internalauth"
)

func BenchmarkVerify(b *testing.B) {
	key := make([]byte, 32)
	now := time.Unix(1700000000, 0).UTC()
	assertion := internalauth.Issue(key, "gateway", "users", "subject", now)
	want := internalauth.Caller{Issuer: "gateway", Subject: "subject"}
	for b.Loop() {
		caller, err := internalauth.Verify(key, assertion, "users", now)
		if err != nil || caller != want {
			b.Fatal("invalid caller")
		}
	}
}
