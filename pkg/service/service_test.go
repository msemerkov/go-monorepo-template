package service_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"log/slog"

	"connectrpc.com/connect"
	"connectrpc.com/grpchealth"
	"github.com/jackc/pgx/v5/pgxpool"

	systemv1 "example.com/acme/gen/go/acme/system/v1"
	"example.com/acme/gen/go/acme/system/v1/systemv1connect"
	"example.com/acme/pkg/config"
	"example.com/acme/pkg/service"
	"example.com/acme/pkg/systeminfo"
	"example.com/acme/pkg/testenv"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

func (b *syncBuffer) Since(offset int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()[offset:]
}

// observability.Init is once per process, so every log record of this test
// binary lands in logs: TestMain makes the first Run call with it as stdout.
var (
	logs          syncBuffer
	firstRunCode  int
	firstRunLogs  string
	firstRunError string
)

const (
	firstRunDBSecret  = "first-run-db-secret"  //nolint:gosec // G101: fake credential in a test fixture
	firstRunDSNSecret = "first-run-dsn-secret" //nolint:gosec // G101: fake credential in a test fixture
)

func TestMain(m *testing.M) {
	var stderr bytes.Buffer
	firstRunCode = service.Run(context.Background(), service.Spec{Name: "example"}, nil, env(map[string]string{
		"HTTP_ADDR":    "no-port",
		"SENTRY_DSN":   "https://" + firstRunDSNSecret + "@sentry.example.com",
		"DATABASE_URL": "mysql://user:" + firstRunDBSecret + "@db/app",
	}), &logs, &stderr)
	firstRunLogs = logs.Since(0)
	firstRunError = stderr.String()
	m.Run()
}

func env(m map[string]string) func(string) string {
	return func(name string) string { return m[name] }
}

// Low-entropy stand-ins of the signing keys used in service tests.
var (
	internalKey = strings.Repeat("i", 32)
	otherKey    = strings.Repeat("o", 32)
)

// withKey adds the signing key serve requires to vars.
func withKey(vars map[string]string) map[string]string {
	m := maps.Clone(vars)
	m["INTERNAL_AUTH_KEY"] = internalKey
	return m
}

type logRecord map[string]any

func parseRecords(t *testing.T, s string) []logRecord {
	t.Helper()
	var out []logRecord
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		if line == "" {
			continue
		}
		var r logRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		out = append(out, r)
	}
	return out
}

func findRecord(recs []logRecord, msg string) logRecord {
	for _, r := range recs {
		if r["msg"] == msg {
			return r
		}
	}
	return nil
}

func stringList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, i := range items {
		s, _ := i.(string)
		out = append(out, s)
	}
	return out
}

func upstreamVars() []string {
	names := make([]string, len(config.Upstreams))
	for i, u := range config.Upstreams {
		names[i] = strings.ToUpper(u) + "_URL"
	}
	return names
}

func gatewayEnv(extra ...string) map[string]string {
	m := map[string]string{
		"INTERNAL_AUTH_KEY": internalKey,
	}
	for _, name := range upstreamVars() {
		m[name] = "http://127.0.0.1:1"
	}
	for i := 0; i+1 < len(extra); i += 2 {
		m[extra[i]] = extra[i+1]
	}
	return m
}

type countingEnv struct {
	calls atomic.Int32
}

func (c *countingEnv) getenv(string) string {
	c.calls.Add(1)
	return ""
}

func TestConfigErrorLogsOneErrorRecord(t *testing.T) {
	if firstRunCode != 1 {
		t.Errorf("exit code = %d, want 1", firstRunCode)
	}
	if firstRunError != "" {
		t.Errorf("stderr = %q, want empty", firstRunError)
	}
	recs := parseRecords(t, firstRunLogs)
	if len(recs) != 1 {
		t.Fatalf("got %d records, want exactly 1: %s", len(recs), firstRunLogs)
	}
	r := recs[0]
	if r["level"] != "ERROR" {
		t.Errorf("level = %v, want ERROR", r["level"])
	}
	if r["component"] != "example" {
		t.Errorf("component = %v, want example", r["component"])
	}
	if r["version"] != systeminfo.BuildVersion() {
		t.Errorf("version = %v, want %s", r["version"], systeminfo.BuildVersion())
	}
	want := []string{"HTTP_ADDR", "SENTRY_DSN", "DATABASE_URL", "NATS_URL", "INTERNAL_AUTH_KEY"}
	msg, _ := r["error"].(string)
	pos := -1
	for _, name := range want {
		i := strings.Index(msg, name)
		if i <= pos {
			t.Errorf("error %q does not list %s in table order", msg, name)
		}
		pos = i
	}
	if got := stringList(r["missing"]); !slices.Equal(got, []string{"NATS_URL", "INTERNAL_AUTH_KEY"}) {
		t.Errorf("missing = %v", got)
	}
	if got := stringList(r["invalid"]); !slices.Equal(got, []string{"HTTP_ADDR", "SENTRY_DSN", "DATABASE_URL"}) {
		t.Errorf("invalid = %v", got)
	}
	for _, secret := range []string{firstRunDBSecret, firstRunDSNSecret, "mysql://"} {
		if strings.Contains(firstRunLogs, secret) {
			t.Errorf("log leaks %q: %s", secret, firstRunLogs)
		}
	}
}

func TestUnknownSubcommand(t *testing.T) {
	tests := []struct {
		service string
		args    []string
		usage   string
	}{
		{"example", []string{"start"}, "использование: example [serve|migrate]\n"},
		{"example", []string{"--help"}, "использование: example [serve|migrate]\n"},
		{"example", []string{"serve", "extra"}, "использование: example [serve|migrate]\n"},
		{"example", []string{"migrate", "up"}, "использование: example [serve|migrate]\n"},
		{"gateway", []string{"start"}, "использование: gateway [serve]\n"},
		{"gateway", []string{""}, "использование: gateway [serve]\n"},
	}
	for _, tt := range tests {
		t.Run(tt.service+" "+strings.Join(tt.args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			getenv := &countingEnv{}
			mark := logs.Len()
			code := service.Run(context.Background(), service.Spec{Name: tt.service}, tt.args, getenv.getenv, &stdout, &stderr)
			if code != 2 {
				t.Errorf("exit code = %d, want 2", code)
			}
			if stderr.String() != tt.usage {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.usage)
			}
			if n := getenv.calls.Load(); n != 0 {
				t.Errorf("config was read (%d getenv calls) before the subcommand was parsed", n)
			}
			if stdout.Len() != 0 || logs.Since(mark) != "" {
				t.Errorf("unexpected log output: %q %q", stdout.String(), logs.Since(mark))
			}
		})
	}
}

func TestGatewayMigrate(t *testing.T) {
	var stdout, stderr bytes.Buffer
	getenv := &countingEnv{}
	mark := logs.Len()
	code := service.Run(context.Background(), service.Spec{Name: "gateway"}, []string{"migrate"}, getenv.getenv, &stdout, &stderr)
	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if got := stderr.String(); got != "gateway: у сервиса нет БД\n" {
		t.Errorf("stderr = %q", got)
	}
	if n := getenv.calls.Load(); n != 0 {
		t.Errorf("config was read (%d getenv calls)", n)
	}
	if logs.Since(mark) != "" {
		t.Errorf("unexpected log output: %s", logs.Since(mark))
	}
}

func TestServeConfigError(t *testing.T) {
	mark := logs.Len()
	code := service.Run(context.Background(), service.Spec{Name: "gateway"}, nil, env(nil), io.Discard, io.Discard)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	recs := parseRecords(t, logs.Since(mark))
	if len(recs) != 1 || recs[0]["level"] != "ERROR" {
		t.Fatalf("records = %v, want one error record", recs)
	}
	want := append(upstreamVars(), "INTERNAL_AUTH_KEY")
	if got := stringList(recs[0]["missing"]); !slices.Equal(got, want) {
		t.Errorf("missing = %v, want %v", got, want)
	}
}

func TestMigrateConfigError(t *testing.T) {
	mark := logs.Len()
	code := service.Run(context.Background(), service.Spec{Name: "example"}, []string{"migrate"}, env(map[string]string{
		"HTTP_ADDR": "ignored-by-migrate",
		"NATS_URL":  "ignored-by-migrate",
		"LOG_LEVEL": "loud",
	}), io.Discard, io.Discard)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	recs := parseRecords(t, logs.Since(mark))
	if len(recs) != 1 || recs[0]["level"] != "ERROR" {
		t.Fatalf("records = %v, want one error record", recs)
	}
	if got := stringList(recs[0]["invalid"]); !slices.Equal(got, []string{"LOG_LEVEL"}) {
		t.Errorf("invalid = %v", got)
	}
	if got := stringList(recs[0]["missing"]); !slices.Equal(got, []string{"DATABASE_URL"}) {
		t.Errorf("missing = %v", got)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestServeListenError(t *testing.T) {
	var lc net.ListenConfig
	busy, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = busy.Close() })

	mark := logs.Len()
	code := service.Run(context.Background(), service.Spec{Name: "gateway"}, []string{"serve"},
		env(gatewayEnv("HTTP_ADDR", busy.Addr().String())), io.Discard, io.Discard)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	r := findRecord(parseRecords(t, logs.Since(mark)), "cannot listen")
	if r == nil || r["level"] != "ERROR" {
		t.Errorf("no error record about the port; logs: %s", logs.Since(mark))
	}
}

type running struct {
	base   string
	cancel context.CancelFunc
	done   chan int
	mark   int
}

// start runs the service on a free port in the background and waits for its
// listening record. HTTP_ADDR must name a real port (config rejects port 0).
func start(t *testing.T, spec service.Spec, vars map[string]string) *running {
	t.Helper()
	vars = maps.Clone(vars)
	vars["HTTP_ADDR"] = freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{base: "http://" + vars["HTTP_ADDR"], cancel: cancel, done: make(chan int, 1), mark: logs.Len()}
	go func() {
		r.done <- service.Run(ctx, spec, []string{"serve"}, env(vars), io.Discard, io.Discard)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.done:
		case <-time.After(15 * time.Second):
			t.Error("service did not stop")
		}
	})

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case code := <-r.done:
			r.done <- code
			t.Fatalf("service exited with %d before listening; logs: %s", code, logs.Since(r.mark))
		default:
		}
		if rec := findRecord(parseRecords(t, logs.Since(r.mark)), "listening"); rec != nil {
			if addr, _ := rec["addr"].(string); "http://"+addr != r.base {
				t.Errorf("listening on %s, want %s", addr, r.base)
			}
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("service did not start listening; logs: %s", logs.Since(r.mark))
	return nil
}

func (r *running) stop(t *testing.T, timeout time.Duration) int {
	t.Helper()
	r.cancel()
	select {
	case code := <-r.done:
		r.done <- code
		return code
	case <-time.After(timeout):
		t.Fatalf("service did not stop within %v", timeout)
		return -1
	}
}

// fetch is safe to call from any goroutine; it returns status, body and
// protocol of a GET.
func fetch(client *http.Client, url string) (int, string, string, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return 0, "", "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, "", "", err
	}
	return resp.StatusCode, strings.TrimSpace(string(b)), resp.Proto, nil
}

func httpGet(t *testing.T, client *http.Client, url string) (int, string, string) {
	t.Helper()
	code, body, proto, err := fetch(client, url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	return code, body, proto
}

func healthStatus(t *testing.T, base string) (grpchealth.Status, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp, err := grpchealth.NewClient(&http.Client{}, base).Check(ctx, &grpchealth.CheckRequest{})
	if err != nil {
		return grpchealth.StatusUnknown, err
	}
	return resp.Status, nil
}

type panickingChecker struct{}

func (panickingChecker) Check(context.Context, *grpchealth.CheckRequest) (*grpchealth.CheckResponse, error) {
	panic("connect-panic-secret")
}

func TestServeGateway(t *testing.T) {
	var gotRuntime service.Runtime
	spec := service.Spec{
		Name: "gateway",
		Routes: func(mux *http.ServeMux, rt service.Runtime) {
			gotRuntime = rt
			mux.HandleFunc("/extra", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "extra")
			})
			mux.HandleFunc("/boom", func(http.ResponseWriter, *http.Request) {
				panic("http-panic-secret")
			})
			path, h := grpchealth.NewHandler(panickingChecker{}, rt.HandlerOptions...)
			mux.Handle("/custom"+path, http.StripPrefix("/custom", h))
		},
	}
	r := start(t, spec, gatewayEnv("UPSTREAM_TIMEOUT", "750ms"))

	if gotRuntime.Config.Service != "gateway" || gotRuntime.Config.UpstreamTimeout != 750*time.Millisecond ||
		len(gotRuntime.Config.Upstreams) != len(config.Upstreams) || gotRuntime.Logger == nil || len(gotRuntime.HandlerOptions) == 0 {
		t.Errorf("Routes got runtime %+v", gotRuntime)
	}
	if gotRuntime.DB != nil || gotRuntime.NATS != nil {
		t.Error("gateway runtime must not hold DB or NATS")
	}

	client := &http.Client{}
	for _, path := range []string{"/healthz", "/readyz"} {
		if code, body, _ := httpGet(t, client, r.base+path); code != http.StatusOK || body != `{"status":"ok"}` {
			t.Errorf("GET %s = %d %s", path, code, body)
		}
	}
	if code, body, _ := httpGet(t, client, r.base+"/extra"); code != http.StatusOK || body != "extra" {
		t.Errorf("GET /extra = %d %s", code, body)
	}

	status, err := healthStatus(t, r.base)
	if err != nil || status != grpchealth.StatusServing {
		t.Errorf("Health/Check = %v, %v; want SERVING", status, err)
	}

	info, err := systemv1connect.NewSystemServiceClient(client, r.base).
		GetInfo(context.Background(), connect.NewRequest(&systemv1.GetInfoRequest{}))
	if err != nil {
		t.Fatalf("GetInfo: %v", err)
	}
	if info.Msg.GetService() != "gateway" || info.Msg.GetVersion() != systeminfo.BuildVersion() ||
		info.Msg.GetCommit() != systeminfo.BuildCommit() || !info.Msg.GetStartedAt().AsTime().Equal(systeminfo.StartedAt) {
		t.Errorf("GetInfo = %v", info.Msg)
	}

	for range 2 {
		code, body, _ := httpGet(t, client, r.base+"/boom")
		if code != http.StatusInternalServerError || body != `{"detail":{"error":"internal_error"}}` {
			t.Errorf("GET /boom = %d %s", code, body)
		}
	}

	_, err = grpchealth.NewClient(client, r.base+"/custom").Check(context.Background(), &grpchealth.CheckRequest{})
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Errorf("panicking Connect handler: code %v (%v), want internal", connect.CodeOf(err), err)
	}
	if err != nil && strings.Contains(err.Error(), "connect-panic-secret") {
		t.Errorf("Connect error leaks the panic: %v", err)
	}

	if code, _, _ := httpGet(t, client, r.base+"/healthz"); code != http.StatusOK {
		t.Errorf("server stopped serving after panics: %d", code)
	}

	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	h2c := &http.Client{Transport: &http.Transport{Protocols: &protocols}}
	t.Cleanup(h2c.CloseIdleConnections)
	if code, _, proto := httpGet(t, h2c, r.base+"/healthz"); code != http.StatusOK || proto != "HTTP/2.0" {
		t.Errorf("h2c GET /healthz = %d over %s", code, proto)
	}
	grpcClient := grpchealth.NewClient(h2c, r.base, connect.WithGRPC())
	if resp, err := grpcClient.Check(context.Background(), &grpchealth.CheckRequest{}); err != nil || resp.Status != grpchealth.StatusServing {
		t.Errorf("gRPC over h2c Check = %v, %v", resp, err)
	}

	client.CloseIdleConnections()
	if code := r.stop(t, 5*time.Second); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	recs := parseRecords(t, logs.Since(r.mark))
	if findRecord(recs, "stopped") == nil {
		t.Errorf("no stopped record; logs: %s", logs.Since(r.mark))
	}
	if rec := findRecord(recs, "http handler panic"); rec == nil || rec["level"] != "ERROR" {
		t.Error("HTTP panic was not logged at error level")
	}
	if rec := findRecord(recs, "connect handler panic"); rec == nil || rec["level"] != "ERROR" {
		t.Error("Connect panic was not logged at error level")
	}
	if rec := findRecord(recs, "internal call rejected"); rec != nil {
		t.Errorf("gateway checked an internal assertion: %v", rec)
	}
}

func TestServeGracefulShutdown(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	spec := service.Spec{Name: "gateway", Routes: func(mux *http.ServeMux, _ service.Runtime) {
		mux.HandleFunc("/slow", func(w http.ResponseWriter, _ *http.Request) {
			close(entered)
			<-release
			_, _ = io.WriteString(w, "finished")
		})
	}}
	r := start(t, spec, gatewayEnv("SHUTDOWN_TIMEOUT", "5s"))

	type result struct {
		code int
		body string
		err  error
	}
	resCh := make(chan result, 1)
	go func() {
		code, body, _, err := fetch(&http.Client{}, r.base+"/slow")
		resCh <- result{code, body, err}
	}()
	<-entered
	r.cancel()

	select {
	case code := <-r.done:
		t.Fatalf("service exited with %d while a request was in flight", code)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if res := <-resCh; res.err != nil || res.code != http.StatusOK || res.body != "finished" {
		t.Errorf("in-flight request got %d %q %v", res.code, res.body, res.err)
	}
	if code := r.stop(t, 5*time.Second); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
}

func TestServeShutdownTimeout(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	spec := service.Spec{Name: "gateway", Routes: func(mux *http.ServeMux, _ service.Runtime) {
		mux.HandleFunc("/stuck", func(http.ResponseWriter, *http.Request) {
			close(entered)
			<-release
		})
	}}
	r := start(t, spec, gatewayEnv("SHUTDOWN_TIMEOUT", "200ms"))

	go func() {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, r.base+"/stuck", nil)
		if err != nil {
			return
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-entered
	begin := time.Now()
	if code := r.stop(t, 3*time.Second); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if elapsed := time.Since(begin); elapsed < 200*time.Millisecond {
		t.Errorf("service stopped after %v, before SHUTDOWN_TIMEOUT", elapsed)
	}
}

func TestConnectOptionsRecoverPanics(t *testing.T) {
	var buf syncBuffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	var calls atomic.Int32
	checker := checkerFunc(func() (*grpchealth.CheckResponse, error) {
		if calls.Add(1) == 1 {
			panic("first-call-panic")
		}
		return &grpchealth.CheckResponse{Status: grpchealth.StatusServing}, nil
	})
	mux := http.NewServeMux()
	mux.Handle(grpchealth.NewHandler(checker, service.ConnectOptions(logger)...))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := grpchealth.NewClient(srv.Client(), srv.URL)

	_, err := client.Check(context.Background(), &grpchealth.CheckRequest{})
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v (%v), want internal", connect.CodeOf(err), err)
	}
	if strings.Contains(err.Error(), "first-call-panic") || strings.Contains(err.Error(), "goroutine") {
		t.Errorf("error leaks the panic: %v", err)
	}

	resp, err := client.Check(context.Background(), &grpchealth.CheckRequest{})
	if err != nil || resp.Status != grpchealth.StatusServing {
		t.Errorf("handler did not keep serving: %v, %v", resp, err)
	}

	recs := parseRecords(t, buf.Since(0))
	rec := findRecord(recs, "connect handler panic")
	if rec == nil {
		t.Fatalf("panic not logged: %s", buf.Since(0))
	}
	if rec["level"] != "ERROR" || rec["panic"] != "first-call-panic" || rec["procedure"] != "/grpc.health.v1.Health/Check" {
		t.Errorf("panic record = %v", rec)
	}
	if s, _ := rec["stack"].(string); s == "" {
		t.Error("panic record has no stack")
	}
}

type checkerFunc func() (*grpchealth.CheckResponse, error)

func (f checkerFunc) Check(context.Context, *grpchealth.CheckRequest) (*grpchealth.CheckResponse, error) {
	return f()
}

func TestConnectOptionsReadMaxBytes(t *testing.T) {
	const limit = 4 << 20
	// grpchealth.CheckRequest{Service: ...} encodes tag (1 byte) + varint length (4 bytes for ~4 MiB).
	const overhead = 5

	var buf syncBuffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	checker := checkerFunc(func() (*grpchealth.CheckResponse, error) {
		return &grpchealth.CheckResponse{Status: grpchealth.StatusServing}, nil
	})
	mux := http.NewServeMux()
	mux.Handle(grpchealth.NewHandler(checker, service.ConnectOptions(logger)...))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	tests := []struct {
		name      string
		size      int
		gzip      bool
		wantError bool
	}{
		{name: "exact 4 MiB uncompressed", size: limit - overhead},
		{name: "exact 4 MiB gzip", size: limit - overhead, gzip: true},
		{name: "over 4 MiB uncompressed", size: limit - overhead + 1, wantError: true},
		{name: "over 4 MiB gzip", size: limit - overhead + 1, gzip: true, wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var opts []connect.ClientOption
			if tt.gzip {
				opts = append(opts, connect.WithSendGzip())
			}
			client := grpchealth.NewClient(srv.Client(), srv.URL, opts...)
			resp, err := client.Check(context.Background(), &grpchealth.CheckRequest{
				Service: strings.Repeat("a", tt.size),
			})
			if !tt.wantError {
				if err != nil || resp.Status != grpchealth.StatusServing {
					t.Fatalf("Check = %v, %v; want serving", resp, err)
				}
				return
			}
			if connect.CodeOf(err) != connect.CodeResourceExhausted {
				t.Errorf("code = %v (%v), want resource_exhausted", connect.CodeOf(err), err)
			}
		})
	}
}

func TestServeDatabaseUnavailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	mark := logs.Len()
	code := service.Run(ctx, service.Spec{Name: "example"}, nil, env(withKey(map[string]string{
		"HTTP_ADDR":    freeAddr(t),
		"DATABASE_URL": "postgres://user:unavailable-secret@" + freeAddr(t) + "/db?sslmode=disable&connect_timeout=1",
		"NATS_URL":     "nats://" + freeAddr(t),
	})), io.Discard, io.Discard)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	out := logs.Since(mark)
	if r := findRecord(parseRecords(t, out), "postgres is not available"); r == nil || r["level"] != "ERROR" {
		t.Errorf("no error record about postgres; logs: %s", out)
	}
	if strings.Contains(out, "unavailable-secret") {
		t.Errorf("log leaks the database password: %s", out)
	}
	if findRecord(parseRecords(t, out), "listening") != nil {
		t.Error("service opened its port without dependencies")
	}
}

func TestMigrateDatabaseUnavailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	mark := logs.Len()
	code := service.Run(ctx, service.Spec{Name: "example"}, []string{"migrate"}, env(map[string]string{
		"DATABASE_URL": "postgres://user:pass@" + freeAddr(t) + "/db?sslmode=disable&connect_timeout=1",
	}), io.Discard, io.Discard)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if r := findRecord(parseRecords(t, logs.Since(mark)), "postgres is not available"); r == nil {
		t.Errorf("no record about postgres; logs: %s", logs.Since(mark))
	}
}

func TestServeNATSUnavailable(t *testing.T) {
	dbURL := testenv.URL(t, "TEST_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	mark := logs.Len()
	code := service.Run(ctx, service.Spec{Name: "example"}, nil, env(withKey(map[string]string{
		"HTTP_ADDR":    freeAddr(t),
		"DATABASE_URL": dbURL,
		"NATS_URL":     "nats://" + freeAddr(t),
	})), io.Discard, io.Discard)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	recs := parseRecords(t, logs.Since(mark))
	if r := findRecord(recs, "nats is not available"); r == nil || r["level"] != "ERROR" {
		t.Errorf("no error record about nats; logs: %s", logs.Since(mark))
	}
	if findRecord(recs, "listening") != nil {
		t.Error("service opened its port without NATS")
	}
}

// tcpProxy forwards to target; pause drops every connection and refuses new
// ones until resume, which simulates losing a dependency after start.
type tcpProxy struct {
	ln     net.Listener
	target string
	mu     sync.Mutex
	paused bool
	conns  map[net.Conn]struct{}
}

func startProxy(t *testing.T, target string) *tcpProxy {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &tcpProxy{ln: ln, target: target, conns: map[net.Conn]struct{}{}}
	go p.serve()
	t.Cleanup(func() {
		_ = ln.Close()
		p.dropAll()
	})
	return p
}

func (p *tcpProxy) addr() string { return p.ln.Addr().String() }

func (p *tcpProxy) serve() {
	for {
		conn, err := p.ln.Accept()
		if err != nil {
			return
		}
		go p.handle(conn)
	}
}

func (p *tcpProxy) handle(conn net.Conn) {
	p.mu.Lock()
	paused := p.paused
	p.mu.Unlock()
	if paused {
		_ = conn.Close()
		return
	}
	var d net.Dialer
	upstream, err := d.DialContext(context.Background(), "tcp", p.target)
	if err != nil {
		_ = conn.Close()
		return
	}
	p.mu.Lock()
	if p.paused {
		p.mu.Unlock()
		_ = conn.Close()
		_ = upstream.Close()
		return
	}
	p.conns[conn] = struct{}{}
	p.conns[upstream] = struct{}{}
	p.mu.Unlock()

	var once sync.Once
	closeBoth := func() {
		once.Do(func() {
			_ = conn.Close()
			_ = upstream.Close()
			p.mu.Lock()
			delete(p.conns, conn)
			delete(p.conns, upstream)
			p.mu.Unlock()
		})
	}
	go func() {
		_, _ = io.Copy(upstream, conn)
		closeBoth()
	}()
	_, _ = io.Copy(conn, upstream)
	closeBoth()
}

func (p *tcpProxy) dropAll() {
	p.mu.Lock()
	conns := make([]net.Conn, 0, len(p.conns))
	for c := range p.conns {
		conns = append(conns, c)
	}
	p.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (p *tcpProxy) pause() {
	p.mu.Lock()
	p.paused = true
	p.mu.Unlock()
	p.dropAll()
}

func (p *tcpProxy) resume() {
	p.mu.Lock()
	p.paused = false
	p.mu.Unlock()
}

func viaProxy(t *testing.T, raw string) (string, *tcpProxy) {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	p := startProxy(t, u.Host)
	u.Host = p.addr()
	return u.String(), p
}

func waitReadiness(t *testing.T, base string, wantCode int, wantHealth grpchealth.Status, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	var lastCode int
	var lastBody string
	for time.Now().Before(deadline) {
		lastCode, lastBody, _ = httpGet(t, client, base+"/readyz")
		if lastCode == wantCode {
			status, err := healthStatus(t, base)
			if err == nil && status == wantHealth {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("readiness did not become %d/%v within %v; last %d %s", wantCode, wantHealth, timeout, lastCode, lastBody)
}

func TestServeDatabaseServiceReadiness(t *testing.T) {
	dbURL, pgProxy := viaProxy(t, testenv.URL(t, "TEST_DATABASE_URL"))
	natsURL, natsProxy := viaProxy(t, testenv.URL(t, "TEST_NATS_URL"))

	var gotRuntime service.Runtime
	spec := service.Spec{Name: "example", Routes: func(_ *http.ServeMux, rt service.Runtime) {
		gotRuntime = rt
	}}
	r := start(t, spec, withKey(map[string]string{
		"DATABASE_URL": dbURL,
		"NATS_URL":     natsURL,
	}))
	if gotRuntime.DB == nil || gotRuntime.NATS == nil {
		t.Fatal("database service runtime lacks DB or NATS")
	}
	var searchPath string
	if err := gotRuntime.DB.QueryRow(context.Background(), "SELECT current_setting('search_path')").Scan(&searchPath); err != nil {
		t.Fatalf("query search_path: %v", err)
	}
	if searchPath != "example" {
		t.Errorf("search_path = %q, want example", searchPath)
	}
	if gotRuntime.NATS.Opts.MaxReconnect >= 0 {
		t.Errorf("NATS MaxReconnect = %d, want unlimited", gotRuntime.NATS.Opts.MaxReconnect)
	}

	client := &http.Client{}
	t.Cleanup(client.CloseIdleConnections)
	if code, body, _ := httpGet(t, client, r.base+"/healthz"); code != http.StatusOK || body != `{"status":"ok"}` {
		t.Errorf("GET /healthz = %d %s", code, body)
	}
	waitReadiness(t, r.base, http.StatusOK, grpchealth.StatusServing, 5*time.Second)

	pgProxy.pause()
	waitReadiness(t, r.base, http.StatusServiceUnavailable, grpchealth.StatusNotServing, 10*time.Second)
	code, body, _ := httpGet(t, client, r.base+"/readyz")
	if code != http.StatusServiceUnavailable || body != `{"detail":{"error":"not_ready"}}` {
		t.Errorf("GET /readyz without postgres = %d %s", code, body)
	}
	if code, _, _ := httpGet(t, client, r.base+"/healthz"); code != http.StatusOK {
		t.Errorf("GET /healthz without postgres = %d, want 200", code)
	}
	pgProxy.resume()
	waitReadiness(t, r.base, http.StatusOK, grpchealth.StatusServing, 10*time.Second)

	natsProxy.pause()
	waitReadiness(t, r.base, http.StatusServiceUnavailable, grpchealth.StatusNotServing, 10*time.Second)
	natsProxy.resume()
	waitReadiness(t, r.base, http.StatusOK, grpchealth.StatusServing, 15*time.Second)

	info, err := systemv1connect.NewSystemServiceClient(client, r.base).
		GetInfo(context.Background(), connect.NewRequest(&systemv1.GetInfoRequest{}))
	if err != nil || info.Msg.GetService() != "example" {
		t.Errorf("GetInfo = %v, %v", info, err)
	}

	client.CloseIdleConnections()
	if code := r.stop(t, 10*time.Second); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if !gotRuntime.NATS.IsClosed() {
		t.Error("NATS connection is still open after shutdown")
	}
	if err := gotRuntime.DB.Ping(context.Background()); err == nil {
		t.Error("database pool still answers after shutdown")
	}
	out := logs.Since(r.mark)
	for i, marker := range credentialMarkers(t, testenv.URL(t, "TEST_DATABASE_URL")) {
		if strings.Contains(out, marker) {
			t.Errorf("log leaks the database password (credential marker #%d)", i)
		}
	}
}

// credentialMarkers avoids matching the bare password: on the default stand
// the user and database names equal it, so pgconn's harmless
// "user=... database=..." text would read as a leak.
func credentialMarkers(t *testing.T, raw string) []string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse database URL: %v", err)
	}
	pw, _ := u.User.Password()
	if pw == "" {
		return nil
	}
	return []string{u.User.String(), ":" + pw + "@", raw}
}

func randomName(t *testing.T) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "test_" + hex.EncodeToString(b)
}

func cleanupSchema(t *testing.T, dbURL, name string) {
	t.Helper()
	if !strings.HasPrefix(name, "test_") {
		t.Fatalf("refusing to drop %q", name)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		pool, err := pgxpool.New(ctx, dbURL)
		if err != nil {
			t.Errorf("cleanup: %v", err)
			return
		}
		defer pool.Close()
		for _, stmt := range []string{
			"DROP SCHEMA IF EXISTS " + name + " CASCADE",
			"DROP TABLE IF EXISTS public.goose_" + name,
		} {
			if _, err := pool.Exec(ctx, stmt); err != nil {
				t.Errorf("cleanup %q: %v", stmt, err)
			}
		}
	})
}

func migrations(name string, extra ...string) fstest.MapFS {
	fsys := fstest.MapFS{
		"00001_create_schema.sql": {Data: []byte("-- +goose Up\nCREATE SCHEMA " + name + ";\n\n-- +goose Down\nDROP SCHEMA " + name + ";\n")},
		"00002_things.sql":        {Data: []byte("-- +goose Up\nCREATE TABLE things (id int);\n\n-- +goose Down\nDROP TABLE things;\n")},
	}
	for i := 0; i+1 < len(extra); i += 2 {
		fsys[extra[i]] = &fstest.MapFile{Data: []byte(extra[i+1])}
	}
	return fsys
}

func TestMigrateSubcommand(t *testing.T) {
	dbURL := testenv.URL(t, "TEST_DATABASE_URL")
	name := randomName(t)
	cleanupSchema(t, dbURL, name)
	spec := service.Spec{Name: name, Migrations: migrations(name)}
	vars := map[string]string{
		"DATABASE_URL": dbURL,
		"NATS_URL":     "nats://" + freeAddr(t),
		"HTTP_ADDR":    "invalid-but-ignored",
	}

	mark := logs.Len()
	if code := service.Run(context.Background(), spec, []string{"migrate"}, env(vars), io.Discard, io.Discard); code != 0 {
		t.Fatalf("first migrate exit code = %d; logs: %s", code, logs.Since(mark))
	}
	rec := findRecord(parseRecords(t, logs.Since(mark)), "migrations applied")
	if rec == nil || !slices.Equal(stringList(rec["applied"]), []string{"00001_create_schema.sql", "00002_things.sql"}) {
		t.Errorf("migrations applied record = %v", rec)
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL AND to_regclass($2) IS NOT NULL",
		name+".things", "public.goose_"+name).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Errorf("%s.things or public.goose_%s is missing", name, name)
	}

	mark = logs.Len()
	if code := service.Run(ctx, spec, []string{"migrate"}, env(vars), io.Discard, io.Discard); code != 0 {
		t.Fatalf("second migrate exit code = %d; logs: %s", code, logs.Since(mark))
	}
	rec = findRecord(parseRecords(t, logs.Since(mark)), "migrations applied")
	if rec == nil || len(stringList(rec["applied"])) != 0 {
		t.Errorf("second migrate applied something: %v", rec)
	}
}

func TestMigrateFailure(t *testing.T) {
	dbURL := testenv.URL(t, "TEST_DATABASE_URL")
	name := randomName(t)
	cleanupSchema(t, dbURL, name)
	spec := service.Spec{Name: name, Migrations: migrations(name, "00003_broken.sql", "-- +goose Up\nCREATE TABLE (;\n")}

	mark := logs.Len()
	code := service.Run(context.Background(), spec, []string{"migrate"}, env(map[string]string{"DATABASE_URL": dbURL}), io.Discard, io.Discard)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if r := findRecord(parseRecords(t, logs.Since(mark)), "migrations failed"); r == nil || r["level"] != "ERROR" {
		t.Errorf("no error record about migrations; logs: %s", logs.Since(mark))
	}
}
