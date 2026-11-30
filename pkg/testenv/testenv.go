package testenv

import (
	"os"
	"testing"
)

// URL returns the infrastructure address from the environment variable name
// and skips the test when it is not set. It is the only sanctioned way for a
// test to skip, and only for a missing infrastructure address.
func URL(tb testing.TB, name string) string {
	tb.Helper()
	v := os.Getenv(name)
	if v == "" {
		tb.Skipf("%s is not set", name) //nolint:forbidigo // the single sanctioned skip: a missing infrastructure address
	}
	return v
}
