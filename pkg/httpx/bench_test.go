package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/acme/pkg/httpx"
)

func BenchmarkOK(b *testing.B) {
	fixture := httptest.NewRecorder()
	for b.Loop() {
		rec := *fixture
		rec.Body.Reset()
		rec.Code = 0
		httpx.OK(&rec)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"status":"ok"}` {
			b.Fatal("invalid response")
		}
	}
}
