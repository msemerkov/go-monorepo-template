package status_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpchealth"
	"google.golang.org/protobuf/types/known/timestamppb"

	systemv1 "example.com/acme/gen/go/acme/system/v1"
	"example.com/acme/gen/go/acme/system/v1/systemv1connect"
	"example.com/acme/pkg/config"
	"example.com/acme/services/gateway/internal/status"
)

var names = []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel"}

var startedAt = time.Date(2026, 11, 16, 12, 30, 45, 0, time.FixedZone("MSK", 3*3600))

const wantStartedAt = "2026-11-16T09:30:45Z"

type behaviour struct {
	health        grpchealth.Status
	healthHang    bool
	healthErr     bool
	infoHang      bool
	infoErr       bool
	noStarted     bool
	healthCalls   *atomic.Int32
	infoCalls     *atomic.Int32
	healthEntered chan struct{}
	release       <-chan struct{}
	ctxCanceled   *atomic.Bool
}

type fakeUpstream struct {
	name string
	b    behaviour
	stop chan struct{}
}

func (f *fakeUpstream) Check(ctx context.Context, _ *grpchealth.CheckRequest) (*grpchealth.CheckResponse, error) {
	if f.b.healthCalls != nil {
		f.b.healthCalls.Add(1)
	}
	if f.b.healthEntered != nil {
		select {
		case f.b.healthEntered <- struct{}{}:
		default:
		}
	}
	if err := f.waitGate(ctx); err != nil {
		return nil, err
	}
	if f.b.healthHang {
		f.hang(ctx)
		return nil, ctx.Err()
	}
	if f.b.healthErr {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("upstream-secret-cause"))
	}
	return &grpchealth.CheckResponse{Status: f.b.health}, nil
}

func (f *fakeUpstream) GetInfo(ctx context.Context, _ *connect.Request[systemv1.GetInfoRequest]) (*connect.Response[systemv1.GetInfoResponse], error) {
	if f.b.infoCalls != nil {
		f.b.infoCalls.Add(1)
	}
	if err := f.waitGate(ctx); err != nil {
		return nil, err
	}
	if f.b.infoHang {
		f.hang(ctx)
		return nil, ctx.Err()
	}
	if f.b.infoErr {
		return nil, connect.NewError(connect.CodeInternal, errors.New("info-secret-cause"))
	}
	msg := &systemv1.GetInfoResponse{Service: f.name, Version: "v-" + f.name, Commit: "c-" + f.name}
	if !f.b.noStarted {
		msg.StartedAt = timestamppb.New(startedAt)
	}
	return connect.NewResponse(msg), nil
}

func (f *fakeUpstream) waitGate(ctx context.Context) error {
	if f.b.release == nil {
		return nil
	}
	select {
	case <-f.b.release:
		return nil
	case <-ctx.Done():
		if f.b.ctxCanceled != nil {
			f.b.ctxCanceled.Store(true)
		}
		return ctx.Err()
	case <-f.stop:
		return context.Canceled
	}
}

func (f *fakeUpstream) hang(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-f.stop:
	}
}

func serving() behaviour { return behaviour{health: grpchealth.StatusServing} }

func startUpstream(t *testing.T, name string, b behaviour) string {
	t.Helper()
	f := &fakeUpstream{name: name, b: b, stop: make(chan struct{})}
	mux := http.NewServeMux()
	mux.Handle(grpchealth.NewHandler(f))
	mux.Handle(systemv1connect.NewSystemServiceHandler(f))
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		close(f.stop)
		srv.Close()
	})
	return srv.URL
}

func closedURL(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return "http://" + addr
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type fixture struct {
	checker *status.Checker
	logs    *syncBuffer
	urls    map[string]string
}

// newFixture starts one fake upstream per name; overrides change the
// behaviour of selected upstreams, and urls replaces the address outright.
func newFixture(t *testing.T, timeout time.Duration, overrides map[string]behaviour, urls map[string]string) fixture {
	t.Helper()
	all := map[string]string{}
	var upstreams []config.Upstream
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		url, ok := urls[name]
		if !ok {
			b, ok := overrides[name]
			if !ok {
				b = serving()
			}
			url = startUpstream(t, name, b)
		}
		all[name] = url
		upstreams = append(upstreams, config.Upstream{Name: name, URL: url})
	}
	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client := &http.Client{}
	t.Cleanup(client.CloseIdleConnections)
	return fixture{checker: status.New(client, upstreams, timeout, logger), logs: logs, urls: all}
}

func assertOrder(t *testing.T, r status.Report) {
	t.Helper()
	got := make([]string, len(r.Services))
	for i, s := range r.Services {
		got[i] = s.Name
	}
	if !slices.Equal(got, names) {
		t.Errorf("service order = %v, want %v", got, names)
	}
}

func assertHealthyWithInfo(t *testing.T, s status.Service) {
	t.Helper()
	if !s.Healthy {
		t.Errorf("%s: healthy = false, want true", s.Name)
	}
	assertInfo(t, s)
}

func assertInfo(t *testing.T, s status.Service) {
	t.Helper()
	if s.Version != "v-"+s.Name || s.Commit != "c-"+s.Name || s.StartedAt != wantStartedAt {
		t.Errorf("%s: info = %q %q %q, want v-%[1]s c-%[1]s %s", s.Name, s.Version, s.Commit, s.StartedAt, wantStartedAt)
	}
}

func assertNoInfo(t *testing.T, s status.Service) {
	t.Helper()
	if s.Version != "" || s.Commit != "" || s.StartedAt != "" {
		t.Errorf("%s: info = %q %q %q, want none", s.Name, s.Version, s.Commit, s.StartedAt)
	}
}

func byName(r status.Report) map[string]status.Service {
	m := map[string]status.Service{}
	for _, s := range r.Services {
		m[s.Name] = s
	}
	return m
}

type logRecord struct {
	Level   string `json:"level"`
	Msg     string `json:"msg"`
	Service string `json:"service"`
}

func logRecords(t *testing.T, s string) []logRecord {
	t.Helper()
	var out []logRecord
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		if line == "" {
			continue
		}
		var r logRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		out = append(out, r)
	}
	return out
}

func assertWarnedOnlyAbout(t *testing.T, logs string, services ...string) {
	t.Helper()
	warned := map[string]bool{}
	for _, r := range logRecords(t, logs) {
		if r.Level != "WARN" {
			t.Errorf("record %q has level %s, want WARN", r.Msg, r.Level)
		}
		warned[r.Service] = true
	}
	for _, s := range services {
		if !warned[s] {
			t.Errorf("no warn record for %s; logs: %s", s, logs)
		}
		delete(warned, s)
	}
	for s := range warned {
		t.Errorf("unexpected warn record for %s", s)
	}
}

func marshal(t *testing.T, r status.Report) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAllHealthy(t *testing.T) {
	f := newFixture(t, 2*time.Second, nil, nil)
	r := f.checker.Check(context.Background())

	if !r.Healthy {
		t.Error("top-level healthy = false, want true")
	}
	if len(r.Services) != 8 {
		t.Fatalf("got %d services, want 8", len(r.Services))
	}
	assertOrder(t, r)
	for _, s := range r.Services {
		assertHealthyWithInfo(t, s)
	}
	if logs := f.logs.String(); logs != "" {
		t.Errorf("healthy poll logged: %s", logs)
	}

	var decoded struct {
		Healthy  bool             `json:"healthy"`
		Services []map[string]any `json:"services"`
	}
	if err := json.Unmarshal([]byte(marshal(t, r)), &decoded); err != nil {
		t.Fatal(err)
	}
	for _, s := range decoded.Services {
		for _, key := range []string{"name", "healthy", "version", "commit", "started_at"} {
			if _, ok := s[key]; !ok {
				t.Errorf("service %v has no %q", s["name"], key)
			}
		}
	}
}

func TestNotServingUpstream(t *testing.T) {
	f := newFixture(t, 2*time.Second, map[string]behaviour{
		"echo": {health: grpchealth.StatusNotServing},
	}, nil)
	r := f.checker.Check(context.Background())

	if r.Healthy {
		t.Error("top-level healthy = true with a NOT_SERVING upstream")
	}
	assertOrder(t, r)
	services := byName(r)
	echo := services["echo"]
	if echo.Healthy {
		t.Error("echo: healthy = true, want false")
	}
	assertInfo(t, echo)
	for _, name := range names {
		if name != "echo" {
			assertHealthyWithInfo(t, services[name])
		}
	}
	assertWarnedOnlyAbout(t, f.logs.String(), "echo")
}

func TestUnknownStatusIsUnhealthy(t *testing.T) {
	f := newFixture(t, 2*time.Second, map[string]behaviour{
		"delta": {health: grpchealth.StatusUnknown},
	}, nil)
	r := f.checker.Check(context.Background())
	if r.Healthy || byName(r)["delta"].Healthy {
		t.Error("UNKNOWN health status must count as unhealthy")
	}
}

func TestUnreachableUpstream(t *testing.T) {
	dead := closedURL(t)
	f := newFixture(t, 2*time.Second, nil, map[string]string{"foxtrot": dead})
	r := f.checker.Check(context.Background())

	if r.Healthy {
		t.Error("top-level healthy = true with an unreachable upstream")
	}
	assertOrder(t, r)
	services := byName(r)
	foxtrot := services["foxtrot"]
	if foxtrot.Healthy {
		t.Error("foxtrot: healthy = true, want false")
	}
	assertNoInfo(t, foxtrot)
	for _, name := range names {
		if name != "foxtrot" {
			assertHealthyWithInfo(t, services[name])
		}
	}
	assertWarnedOnlyAbout(t, f.logs.String(), "foxtrot")

	body := marshal(t, r)
	host := strings.TrimPrefix(dead, "http://")
	for _, leak := range []string{host, "refused", "unavailable", "dial", "error"} {
		if strings.Contains(body, leak) {
			t.Errorf("response leaks %q: %s", leak, body)
		}
	}
	var decoded struct {
		Services []map[string]any `json:"services"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatal(err)
	}
	for _, s := range decoded.Services {
		if s["name"] != "foxtrot" {
			continue
		}
		for _, key := range []string{"version", "commit", "started_at"} {
			if _, ok := s[key]; ok {
				t.Errorf("unreachable service carries %q: %v", key, s)
			}
		}
		if s["healthy"] != false {
			t.Errorf("foxtrot healthy = %v", s["healthy"])
		}
	}
}

func TestHealthErrorAndInfoErrorStayOutOfResponse(t *testing.T) {
	f := newFixture(t, 2*time.Second, map[string]behaviour{
		"charlie": {healthErr: true},
		"golf":    {health: grpchealth.StatusServing, infoErr: true},
	}, nil)
	r := f.checker.Check(context.Background())
	services := byName(r)

	charlie := services["charlie"]
	if charlie.Healthy {
		t.Error("charlie: healthy = true after a failed Check")
	}
	assertInfo(t, charlie)

	golf := services["golf"]
	if !golf.Healthy {
		t.Error("golf: healthy = false, but Check returned SERVING")
	}
	assertNoInfo(t, golf)

	if r.Healthy {
		t.Error("top-level healthy = true with a failing charlie")
	}
	body := marshal(t, r)
	for _, leak := range []string{"secret-cause", "unavailable", "internal"} {
		if strings.Contains(body, leak) {
			t.Errorf("response leaks %q: %s", leak, body)
		}
	}
	logs := f.logs.String()
	assertWarnedOnlyAbout(t, logs, "charlie", "golf")
	if !strings.Contains(logs, "upstream-secret-cause") || !strings.Contains(logs, "info-secret-cause") {
		t.Errorf("warn records should carry the cause: %s", logs)
	}
}

func TestMissingStartedAt(t *testing.T) {
	f := newFixture(t, 2*time.Second, map[string]behaviour{
		"bravo": {health: grpchealth.StatusServing, noStarted: true},
	}, nil)
	bravo := byName(f.checker.Check(context.Background()))["bravo"]
	if !bravo.Healthy || bravo.Version != "v-bravo" || bravo.Commit != "c-bravo" {
		t.Errorf("bravo = %+v", bravo)
	}
	if bravo.StartedAt != "" {
		t.Errorf("started_at = %q, want empty", bravo.StartedAt)
	}
}

func TestHangingUpstreamRespectsTimeout(t *testing.T) {
	const timeout = 300 * time.Millisecond
	f := newFixture(t, timeout, map[string]behaviour{
		"hotel": {healthHang: true, infoHang: true},
	}, nil)

	start := time.Now()
	r := f.checker.Check(context.Background())
	elapsed := time.Since(start)

	if elapsed > timeout+time.Second {
		t.Errorf("Check took %v with one hanging upstream, budget %v", elapsed, timeout+time.Second)
	}
	if r.Healthy {
		t.Error("top-level healthy = true with a hanging upstream")
	}
	assertOrder(t, r)
	services := byName(r)
	hotel := services["hotel"]
	if hotel.Healthy {
		t.Error("hotel: healthy = true, want false")
	}
	assertNoInfo(t, hotel)
	for _, name := range names {
		if name != "hotel" {
			assertHealthyWithInfo(t, services[name])
		}
	}
	assertWarnedOnlyAbout(t, f.logs.String(), "hotel")
}

func TestUpstreamsArePolledInParallel(t *testing.T) {
	const timeout = 300 * time.Millisecond
	overrides := map[string]behaviour{}
	for _, name := range names {
		overrides[name] = behaviour{healthHang: true, infoHang: true}
	}
	f := newFixture(t, timeout, overrides, nil)

	start := time.Now()
	r := f.checker.Check(context.Background())
	elapsed := time.Since(start)

	if elapsed > timeout+time.Second {
		t.Errorf("Check took %v with all upstreams hanging; sequential polling?", elapsed)
	}
	if r.Healthy {
		t.Error("top-level healthy = true")
	}
	for _, s := range r.Services {
		if s.Healthy {
			t.Errorf("%s: healthy = true", s.Name)
		}
		assertNoInfo(t, s)
	}
	assertWarnedOnlyAbout(t, f.logs.String(), names...)
}

func TestCheckAndInfoRunIndependently(t *testing.T) {
	const timeout = 300 * time.Millisecond
	f := newFixture(t, timeout, map[string]behaviour{
		"alpha": {healthHang: true},
		"bravo": {health: grpchealth.StatusServing, infoHang: true},
	}, nil)

	start := time.Now()
	r := f.checker.Check(context.Background())
	if elapsed := time.Since(start); elapsed > timeout+time.Second {
		t.Errorf("Check took %v", elapsed)
	}
	services := byName(r)

	alpha := services["alpha"]
	if alpha.Healthy {
		t.Error("alpha: healthy = true while Check hangs")
	}
	assertInfo(t, alpha)

	bravo := services["bravo"]
	if !bravo.Healthy {
		t.Error("bravo: healthy = false although Check returned SERVING")
	}
	assertNoInfo(t, bravo)
}

func TestParentContextCancellation(t *testing.T) {
	overrides := map[string]behaviour{"delta": {healthHang: true, infoHang: true}}
	f := newFixture(t, 10*time.Second, overrides, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	r := f.checker.Check(ctx)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Check ignored the request context: %v", elapsed)
	}
	if byName(r)["delta"].Healthy {
		t.Error("delta: healthy = true")
	}
}

func TestNewSortsUpstreams(t *testing.T) {
	url := startUpstream(t, "x", serving())
	upstreams := []config.Upstream{
		{Name: "golf", URL: url},
		{Name: "alpha", URL: url},
		{Name: "foxtrot", URL: url},
	}
	logger := slog.New(slog.NewJSONHandler(&syncBuffer{}, nil))
	r := status.New(&http.Client{}, upstreams, time.Second, logger).Check(context.Background())
	got := []string{}
	for _, s := range r.Services {
		got = append(got, s.Name)
	}
	if want := []string{"alpha", "foxtrot", "golf"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if upstreams[0].Name != "golf" {
		t.Error("New reordered the caller's slice")
	}
}

func TestCoalescesConcurrentChecksAndSeparatesWaves(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 16)

	var alphaHealthCalls, alphaInfoCalls atomic.Int32
	var bravoHealthCalls, bravoInfoCalls atomic.Int32

	alphaURL := startUpstream(t, "alpha", behaviour{
		health:        grpchealth.StatusServing,
		healthCalls:   &alphaHealthCalls,
		infoCalls:     &alphaInfoCalls,
		healthEntered: entered,
		release:       release,
	})
	bravoURL := startUpstream(t, "bravo", behaviour{
		health:      grpchealth.StatusServing,
		healthCalls: &bravoHealthCalls,
		infoCalls:   &bravoInfoCalls,
		release:     release,
	})

	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client := &http.Client{}
	t.Cleanup(client.CloseIdleConnections)
	checker := status.New(client, []config.Upstream{
		{Name: "alpha", URL: alphaURL},
		{Name: "bravo", URL: bravoURL},
	}, 2*time.Second, logger)

	const callers = 10
	reports := make([]status.Report, callers)
	startGate := make(chan struct{})
	var ready, done sync.WaitGroup
	ready.Add(callers)
	for i := range callers {
		done.Go(func() {
			ready.Done()
			<-startGate
			reports[i] = checker.Check(context.Background())
		})
	}
	ready.Wait()
	close(startGate)

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first poll to reach upstream")
	}
	time.Sleep(30 * time.Millisecond)
	close(release)
	done.Wait()

	if alphaHealthCalls.Load() != 1 || alphaInfoCalls.Load() != 1 {
		t.Errorf("alpha calls = (%d health, %d info), want (1, 1)", alphaHealthCalls.Load(), alphaInfoCalls.Load())
	}
	if bravoHealthCalls.Load() != 1 || bravoInfoCalls.Load() != 1 {
		t.Errorf("bravo calls = (%d health, %d info), want (1, 1)", bravoHealthCalls.Load(), bravoInfoCalls.Load())
	}

	for i, r := range reports {
		if !r.Healthy || len(r.Services) != 2 {
			t.Fatalf("caller %d report = %+v", i, r)
		}
		assertHealthyWithInfo(t, r.Services[0])
		assertHealthyWithInfo(t, r.Services[1])
	}

	// Mutating one caller's returned Services slice must not affect other callers.
	reports[0].Services[0].Name = "mutated"
	for i := 1; i < callers; i++ {
		if reports[i].Services[0].Name != "alpha" {
			t.Errorf("caller %d Services[0].Name = %q after mutating caller 0, want alpha", i, reports[i].Services[0].Name)
		}
	}

	seq := checker.Check(context.Background())
	if !seq.Healthy {
		t.Errorf("sequential Check healthy = false, want true")
	}
	if alphaHealthCalls.Load() != 2 || alphaInfoCalls.Load() != 2 {
		t.Errorf("after sequential poll alpha calls = (%d, %d), want (2, 2)", alphaHealthCalls.Load(), alphaInfoCalls.Load())
	}
	if bravoHealthCalls.Load() != 2 || bravoInfoCalls.Load() != 2 {
		t.Errorf("after sequential poll bravo calls = (%d, %d), want (2, 2)", bravoHealthCalls.Load(), bravoInfoCalls.Load())
	}
	if logs.String() != "" {
		t.Errorf("unexpected logs: %s", logs.String())
	}
}

func TestSoleCallerCancellationSuppressesWarn(t *testing.T) {
	entered := make(chan struct{}, 16)
	f := newFixture(t, 10*time.Second, map[string]behaviour{
		"delta": {healthHang: true, infoHang: true, healthEntered: entered},
	}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var r status.Report
	done := make(chan struct{})
	go func() {
		r = f.checker.Check(ctx)
		close(done)
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for upstream poll to start")
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Check did not return promptly after sole caller cancellation")
	}

	if r.Healthy {
		t.Error("top-level healthy = true after cancellation")
	}
	if byName(r)["delta"].Healthy {
		t.Error("delta: healthy = true after cancellation")
	}
	if got := f.logs.String(); got != "" {
		t.Errorf("expected zero WARN logs on parent cancellation, got: %s", got)
	}
}

func TestCanceledCallerDoesNotCancelOtherCoalescedCallers(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 16)
	var healthCalls atomic.Int32
	var upstreamCanceled atomic.Bool

	alphaURL := startUpstream(t, "alpha", behaviour{
		health:        grpchealth.StatusServing,
		healthCalls:   &healthCalls,
		healthEntered: entered,
		release:       release,
		ctxCanceled:   &upstreamCanceled,
	})
	bravoURL := startUpstream(t, "bravo", serving())

	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client := &http.Client{}
	t.Cleanup(client.CloseIdleConnections)
	checker := status.New(client, []config.Upstream{
		{Name: "alpha", URL: alphaURL},
		{Name: "bravo", URL: bravoURL},
	}, 5*time.Second, logger)

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()

	var rA, rB status.Report
	doneA := make(chan struct{})
	doneB := make(chan struct{})

	go func() {
		rA = checker.Check(ctxA)
		close(doneA)
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for caller A poll to reach upstream")
	}

	go func() {
		rB = checker.Check(context.Background())
		close(doneB)
	}()
	time.Sleep(30 * time.Millisecond)

	cancelA()
	select {
	case <-doneA:
	case <-time.After(2 * time.Second):
		t.Fatal("caller A did not return promptly after canceling its ctx")
	}
	if rA.Healthy {
		t.Error("caller A report healthy = true, want false")
	}
	if upstreamCanceled.Load() {
		t.Error("upstream context was canceled when caller B was still waiting")
	}

	close(release)
	select {
	case <-doneB:
	case <-time.After(2 * time.Second):
		t.Fatal("caller B did not complete after gate opened")
	}
	if !rB.Healthy || len(rB.Services) != 2 {
		t.Fatalf("caller B report = %+v, want healthy with 2 services", rB)
	}
	assertHealthyWithInfo(t, rB.Services[0])
	assertHealthyWithInfo(t, rB.Services[1])
	if healthCalls.Load() != 1 {
		t.Errorf("healthCalls = %d, want 1", healthCalls.Load())
	}
	if got := logs.String(); got != "" {
		t.Errorf("expected zero WARN logs, got: %s", got)
	}
}
