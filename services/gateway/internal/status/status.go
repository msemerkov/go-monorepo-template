package status

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpchealth"

	systemv1 "example.com/acme/gen/go/acme/system/v1"
	"example.com/acme/gen/go/acme/system/v1/systemv1connect"
	"example.com/acme/pkg/config"
)

type Report struct {
	Healthy  bool      `json:"healthy"`
	Services []Service `json:"services"`
}

type Service struct {
	Name      string `json:"name"`
	Healthy   bool   `json:"healthy"`
	Version   string `json:"version,omitempty"`
	Commit    string `json:"commit,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
}

type upstream struct {
	name   string
	health *grpchealth.Client
	system systemv1connect.SystemServiceClient
}

type Checker struct {
	upstreams []upstream
	timeout   time.Duration
	logger    *slog.Logger
}

// New builds a checker that polls upstreams in alphabetical order of name;
// timeout is the budget for each upstream.
func New(httpClient connect.HTTPClient, upstreams []config.Upstream, timeout time.Duration, logger *slog.Logger) *Checker {
	sorted := slices.SortedFunc(slices.Values(upstreams), func(a, b config.Upstream) int {
		return cmp.Compare(a.Name, b.Name)
	})
	c := &Checker{timeout: timeout, logger: logger}
	for _, u := range sorted {
		c.upstreams = append(c.upstreams, upstream{
			name:   u.Name,
			health: grpchealth.NewClient(httpClient, u.URL),
			system: systemv1connect.NewSystemServiceClient(httpClient, u.URL),
		})
	}
	return c
}

func (c *Checker) Check(ctx context.Context) Report {
	services := make([]Service, len(c.upstreams))
	var wg sync.WaitGroup
	for i, u := range c.upstreams {
		wg.Go(func() {
			services[i] = c.checkOne(ctx, u)
		})
	}
	wg.Wait()

	report := Report{Healthy: true, Services: services}
	for _, s := range services {
		if !s.Healthy {
			report.Healthy = false
		}
	}
	return report
}

func (c *Checker) checkOne(ctx context.Context, u upstream) Service {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var (
		wg        sync.WaitGroup
		health    *grpchealth.CheckResponse
		healthErr error
		info      *connect.Response[systemv1.GetInfoResponse]
		infoErr   error
	)
	wg.Go(func() {
		health, healthErr = u.health.Check(ctx, &grpchealth.CheckRequest{})
	})
	wg.Go(func() {
		info, infoErr = u.system.GetInfo(ctx, connect.NewRequest(&systemv1.GetInfoRequest{}))
	})
	wg.Wait()

	s := Service{Name: u.name}
	switch {
	case healthErr != nil:
		c.logger.WarnContext(ctx, "upstream health check failed", slog.String("service", u.name), slog.Any("error", healthErr))
	case health.Status != grpchealth.StatusServing:
		c.logger.WarnContext(ctx, "upstream is not serving", slog.String("service", u.name), slog.String("status", health.Status.String()))
	default:
		s.Healthy = true
	}
	if infoErr != nil {
		c.logger.WarnContext(ctx, "upstream info request failed", slog.String("service", u.name), slog.Any("error", infoErr))
		return s
	}
	s.Version = info.Msg.GetVersion()
	s.Commit = info.Msg.GetCommit()
	if ts := info.Msg.GetStartedAt(); ts != nil {
		s.StartedAt = ts.AsTime().UTC().Format(time.RFC3339)
	}
	return s
}
