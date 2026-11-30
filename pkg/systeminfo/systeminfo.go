package systeminfo

import (
	"context"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	systemv1 "example.com/acme/gen/go/acme/system/v1"
	"example.com/acme/gen/go/acme/system/v1/systemv1connect"
)

const (
	defaultVersion = "dev"
	defaultCommit  = "unknown"
)

// Version and Commit are set at build time via -ldflags -X.
var (
	Version = defaultVersion
	Commit  = defaultCommit
)

var StartedAt = time.Now().UTC()

func BuildVersion() string {
	if Version == "" {
		return defaultVersion
	}
	return Version
}

func BuildCommit() string {
	if Commit == "" {
		return defaultCommit
	}
	return Commit
}

type systemService struct {
	service string
}

func NewHandler(service string, opts ...connect.HandlerOption) (string, http.Handler) {
	return systemv1connect.NewSystemServiceHandler(&systemService{service: service}, opts...)
}

func (s *systemService) GetInfo(
	_ context.Context,
	_ *connect.Request[systemv1.GetInfoRequest],
) (*connect.Response[systemv1.GetInfoResponse], error) {
	return connect.NewResponse(&systemv1.GetInfoResponse{
		Service:   s.service,
		Version:   BuildVersion(),
		Commit:    BuildCommit(),
		StartedAt: timestamppb.New(StartedAt),
	}), nil
}
