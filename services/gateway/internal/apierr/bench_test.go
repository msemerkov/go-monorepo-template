package apierr_test

import (
	"errors"
	"testing"

	"connectrpc.com/connect"

	commonv1 "example.com/acme/gen/go/acme/common/v1"
	"example.com/acme/services/gateway/internal/apierr"
)

func BenchmarkDetailCode(b *testing.B) {
	detail, err := connect.NewErrorDetail(&commonv1.ErrorDetail{Code: "invalid_input"})
	if err != nil {
		b.Fatal(err)
	}
	rpcErr := connect.NewError(connect.CodeInvalidArgument, errors.New("bad input"))
	rpcErr.AddDetail(detail)
	for b.Loop() {
		if apierr.DetailCode(rpcErr) != "invalid_input" {
			b.Fatal("missing error detail")
		}
	}
}
