package testenv_test

import (
	"fmt"
	"os"
	"testing"

	"example.com/acme/pkg/testenv"
)

const varName = "TESTENV_TEST_URL"

func TestURLReturnsValue(t *testing.T) {
	const want = "postgres://localhost:5432/db"
	t.Setenv(varName, want)

	if got := testenv.URL(t, varName); got != want {
		t.Errorf("URL() = %q, want %q", got, want)
	}
}

func TestURLSkipsWithoutValue(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T)
	}{
		{
			name: "unset",
			prepare: func(t *testing.T) {
				// t.Setenv registers the restore of the original value before the unset.
				t.Setenv(varName, "")
				if err := os.Unsetenv(varName); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:    "empty",
			prepare: func(t *testing.T) { t.Setenv(varName, "") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.prepare(t)

			var sub *testing.T
			continued := false
			t.Run("url", func(t *testing.T) {
				sub = t
				testenv.URL(t, varName)
				continued = true
			})

			if !sub.Skipped() {
				t.Error("URL did not skip the test")
			}
			if continued {
				t.Error("the test continued after URL")
			}
		})
	}
}

// skipRecorder records the Skipf message instead of stopping the test, so the
// message itself can be asserted.
type skipRecorder struct {
	testing.TB
	msg string
}

func (r *skipRecorder) Skipf(format string, args ...any) {
	r.msg = fmt.Sprintf(format, args...)
}

func TestURLSkipMessage(t *testing.T) {
	t.Setenv(varName, "")
	r := &skipRecorder{TB: t}

	testenv.URL(r, varName)

	if want := varName + " is not set"; r.msg != want {
		t.Errorf("skip message = %q, want %q", r.msg, want)
	}
}
