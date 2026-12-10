package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpchealth"

	systemv1 "example.com/acme/gen/go/acme/system/v1"
	"example.com/acme/gen/go/acme/system/v1/systemv1connect"
	"example.com/acme/pkg/internalauth"
	"example.com/acme/pkg/service"
	"example.com/acme/pkg/testenv"
)

type steps struct {
	mu   sync.Mutex
	list []string
}

func (s *steps) add(step string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, step)
}

func (s *steps) get() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list)
}

func portOpen(addr string) bool {
	var d net.Dialer
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func TestServeStartRunsBeforeRoutesAndPort(t *testing.T) {
	var order steps
	var deadline, calledAt time.Time
	var hasDeadline, portWasOpen bool
	var startRT, routesRT service.Runtime
	spec := service.Spec{
		Name: "gateway",
		Start: func(ctx context.Context, rt service.Runtime) error {
			calledAt = time.Now()
			order.add("start")
			deadline, hasDeadline = ctx.Deadline()
			portWasOpen = portOpen(rt.Config.HTTPAddr)
			startRT = rt
			return nil
		},
		Routes: func(_ *http.ServeMux, rt service.Runtime) {
			order.add("routes")
			routesRT = rt
		},
	}
	begin := time.Now()
	r := start(t, spec, gatewayEnv())

	if got := order.get(); !slices.Equal(got, []string{"start", "routes"}) {
		t.Errorf("order = %v, want [start routes]", got)
	}
	if portWasOpen {
		t.Error("the port was open while Start ran")
	}
	if !hasDeadline || deadline.After(calledAt.Add(10*time.Second)) || deadline.Before(begin.Add(9*time.Second)) {
		t.Errorf("Start context deadline = %v (set %v), want the 10 s startup deadline set before Start", deadline, hasDeadline)
	}
	if startRT.Config.Service != "gateway" || startRT.Logger == nil || startRT.Logger != routesRT.Logger ||
		len(startRT.HandlerOptions) == 0 || len(startRT.HandlerOptions) != len(routesRT.HandlerOptions) {
		t.Errorf("Start got runtime %+v, Routes got %+v", startRT, routesRT)
	}
	if code := r.stop(t, 5*time.Second); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
}

func runWithoutPort(t *testing.T, ctx context.Context, spec service.Spec) (int, []logRecord, time.Duration) {
	t.Helper()
	vars := gatewayEnv("HTTP_ADDR", freeAddr(t))
	mark := logs.Len()
	begin := time.Now()
	code := service.Run(ctx, spec, nil, env(vars), io.Discard, io.Discard)
	elapsed := time.Since(begin)
	if portOpen(vars["HTTP_ADDR"]) {
		t.Error("the port is still open after Run returned")
	}
	recs := parseRecords(t, logs.Since(mark))
	if findRecord(recs, "listening") != nil {
		t.Error("service opened its port although Start did not succeed")
	}
	return code, recs, elapsed
}

func TestServeStartFailure(t *testing.T) {
	var routes bool
	spec := service.Spec{
		Name:   "gateway",
		Start:  func(context.Context, service.Runtime) error { return errors.New("stream setup refused") },
		Routes: func(*http.ServeMux, service.Runtime) { routes = true },
	}
	code, recs, _ := runWithoutPort(t, context.Background(), spec)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if rec := findRecord(recs, "start failed"); rec == nil || rec["level"] != "ERROR" {
		t.Errorf("no error record about Start; records: %v", recs)
	}
	if routes {
		t.Error("Routes ran after Start failed")
	}
}

func TestServeStartPanic(t *testing.T) {
	var routes bool
	spec := service.Spec{
		Name:   "gateway",
		Start:  func(context.Context, service.Runtime) error { panic("start boom") },
		Routes: func(*http.ServeMux, service.Runtime) { routes = true },
	}
	code, recs, _ := runWithoutPort(t, context.Background(), spec)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if rec := findRecord(recs, "start failed"); rec == nil || rec["level"] != "ERROR" {
		t.Errorf("no error record about Start; records: %v", recs)
	}
	if routes {
		t.Error("Routes ran after Start panicked")
	}
}

func TestServeStartPanicClosesDependencies(t *testing.T) {
	dbURL := testenv.URL(t, "TEST_DATABASE_URL")
	natsURL := testenv.URL(t, "TEST_NATS_URL")
	var gotRT service.Runtime
	var routes bool
	spec := service.Spec{
		Name: "example",
		Start: func(_ context.Context, rt service.Runtime) error {
			gotRT = rt
			panic("start-panic-secret")
		},
		Routes: func(*http.ServeMux, service.Runtime) { routes = true },
	}
	vars := withKey(map[string]string{
		"HTTP_ADDR":    freeAddr(t),
		"DATABASE_URL": dbURL,
		"NATS_URL":     natsURL,
	})
	mark := logs.Len()
	code := service.Run(context.Background(), spec, nil, env(vars), io.Discard, io.Discard)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	recs := parseRecords(t, logs.Since(mark))
	if rec := findRecord(recs, "start failed"); rec == nil || rec["level"] != "ERROR" {
		t.Errorf("no error record about Start; records: %v", recs)
	}
	if routes {
		t.Error("Routes ran after Start panicked")
	}
	if gotRT.NATS == nil || !gotRT.NATS.IsClosed() {
		t.Error("NATS connection was not closed after Start panicked")
	}
	if gotRT.DB == nil {
		t.Fatal("DB was not opened before Start")
	}
	if err := gotRT.DB.Ping(context.Background()); err == nil {
		t.Error("DB pool was not closed after Start panicked")
	}
}

func TestServeStartHangingPastTheDeadline(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var routes bool
	spec := service.Spec{
		Name: "gateway",
		Start: func(context.Context, service.Runtime) error {
			<-release
			return nil
		},
		Routes: func(*http.ServeMux, service.Runtime) { routes = true },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	code, recs, elapsed := runWithoutPort(t, ctx, spec)
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if elapsed < 1400*time.Millisecond || elapsed > 5*time.Second {
		t.Errorf("Run returned after %v, want at the 1.5 s deadline", elapsed)
	}
	if rec := findRecord(recs, "start failed"); rec == nil || rec["level"] != "ERROR" {
		t.Errorf("no error record about Start; records: %v", recs)
	}
	if routes {
		t.Error("Routes ran although Start never returned")
	}
}

func TestServeKeyErrorsNameVariablesOnly(t *testing.T) {
	tests := []struct {
		name    string
		service string
		vars    map[string]string
		missing []string
		invalid []string
	}{
		{
			name: "example with a short key", service: "example",
			vars: map[string]string{
				"DATABASE_URL": "postgres://h/db", "NATS_URL": "nats://h:4222",
				"INTERNAL_AUTH_KEY": "short-key-value-0451",
			},
			invalid: []string{"INTERNAL_AUTH_KEY"},
		},
		{
			name: "gateway with a short key", service: "gateway",
			vars:    gatewayEnv("INTERNAL_AUTH_KEY", "short-key-value-0451"),
			invalid: []string{"INTERNAL_AUTH_KEY"},
		},
		{
			name: "example with missing key", service: "example",
			vars: map[string]string{
				"DATABASE_URL": "postgres://h/db", "NATS_URL": "nats://h:4222",
			},
			missing: []string{"INTERNAL_AUTH_KEY"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mark := logs.Len()
			code := service.Run(context.Background(), service.Spec{Name: tt.service}, nil, env(tt.vars), io.Discard, io.Discard)
			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			out := logs.Since(mark)
			recs := parseRecords(t, out)
			if len(recs) != 1 || recs[0]["level"] != "ERROR" {
				t.Fatalf("records = %v, want one error record", recs)
			}
			if got := stringList(recs[0]["missing"]); !slices.Equal(got, tt.missing) {
				t.Errorf("missing = %v, want %v", got, tt.missing)
			}
			if got := stringList(recs[0]["invalid"]); !slices.Equal(got, tt.invalid) {
				t.Errorf("invalid = %v, want %v", got, tt.invalid)
			}
			if strings.Contains(out, "short-key-value-0451") {
				t.Errorf("log leaks a key value: %s", out)
			}
		})
	}
}

type caller struct {
	mu     sync.Mutex
	c      internalauth.Caller
	ok     bool
	called int
}

func (c *caller) set(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.c, c.ok = internalauth.FromContext(ctx)
	c.called++
}

func (c *caller) get() (internalauth.Caller, bool, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.c, c.ok, c.called
}

func request(t *testing.T, client *http.Client, url, assertion string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if assertion != "" {
		req.Header.Set(internalauth.Header, assertion)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(body))
}

func connectCode(body string) string {
	var e struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal([]byte(body), &e)
	return e.Code
}

func connectMessage(body string) string {
	var e struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal([]byte(body), &e)
	return e.Message
}

// rejections returns the records Middleware wrote about rejected calls.
func rejections(t *testing.T, out string) []logRecord {
	t.Helper()
	var recs []logRecord
	for _, r := range parseRecords(t, out) {
		if r["msg"] == "internal call rejected" {
			recs = append(recs, r)
		}
	}
	return recs
}

// A service other than gateway admits a request outside health, readiness
// and SystemService only with an assertion addressed to it.
func TestServeRequiresAssertionsOutsideGateway(t *testing.T) {
	dbURL := testenv.URL(t, "TEST_DATABASE_URL")
	natsURL := testenv.URL(t, "TEST_NATS_URL")

	var order steps
	var startRT service.Runtime
	var deadline, calledAt time.Time
	var seen caller
	const echo = "/acme.example.v1.TestService/Echo"
	spec := service.Spec{
		Name: "example",
		Start: func(ctx context.Context, rt service.Runtime) error {
			calledAt = time.Now()
			order.add("start")
			deadline, _ = ctx.Deadline()
			startRT = rt
			return rt.DB.Ping(ctx)
		},
		Routes: func(mux *http.ServeMux, _ service.Runtime) {
			order.add("routes")
			mux.HandleFunc(echo, func(w http.ResponseWriter, r *http.Request) {
				seen.set(r.Context())
				_, _ = io.WriteString(w, "echo")
			})
			mux.HandleFunc("/boom", func(http.ResponseWriter, *http.Request) { panic("protected-panic") })
		},
	}
	r := start(t, spec, withKey(map[string]string{"DATABASE_URL": dbURL, "NATS_URL": natsURL}))

	if got := order.get(); !slices.Equal(got, []string{"start", "routes"}) {
		t.Errorf("order = %v, want [start routes]", got)
	}
	if startRT.DB == nil || startRT.NATS == nil || !startRT.NATS.IsConnected() {
		t.Error("Start ran before the dependencies were ready")
	}
	if deadline.IsZero() || deadline.After(calledAt.Add(10*time.Second)) {
		t.Errorf("Start context deadline = %v, want the startup deadline set before Start", deadline)
	}

	client := &http.Client{}
	t.Cleanup(client.CloseIdleConnections)
	for _, path := range []string{"/healthz", "/readyz"} {
		if code, body, _ := httpGet(t, client, r.base+path); code != http.StatusOK || body != `{"status":"ok"}` {
			t.Errorf("unsigned GET %s = %d %s", path, code, body)
		}
	}
	if status, err := healthStatus(t, r.base); err != nil || status != grpchealth.StatusServing {
		t.Errorf("unsigned Health/Check = %v, %v", status, err)
	}
	info, err := systemv1connect.NewSystemServiceClient(client, r.base).
		GetInfo(context.Background(), connect.NewRequest(&systemv1.GetInfoRequest{}))
	if err != nil || info.Msg.GetService() != "example" {
		t.Errorf("unsigned GetInfo = %v, %v", info, err)
	}
	if recs := rejections(t, logs.Since(r.mark)); len(recs) != 0 {
		t.Errorf("open paths were logged as rejected calls: %v", recs)
	}

	now := time.Now().UTC()
	rejected := map[string]struct {
		assertion string
		reason    string
	}{
		"none":           {"", "missing"},
		"other audience": {internalauth.Issue([]byte(internalKey), "gateway", "other", "5", now), "wrong_audience"},
		"other key":      {internalauth.Issue([]byte(otherKey), "gateway", "example", "5", now), "bad_signature"},
		"expired":        {internalauth.Issue([]byte(internalKey), "gateway", "example", "5", now.Add(-time.Minute)), "expired"},
	}
	procedures := map[string]string{echo: echo, "/unknown": "other", "/boom": "other"}
	for name, tt := range rejected {
		for path, procedure := range procedures {
			mark := logs.Len()
			code, body := request(t, client, r.base+path, tt.assertion)
			if code != http.StatusUnauthorized || connectCode(body) != "unauthenticated" || connectMessage(body) != "internal_auth_rejected" {
				t.Errorf("%s: POST %s = %d %s, want Connect unauthenticated internal_auth_rejected", name, path, code, body)
			}
			// The service's own logger gets one warn per rejection.
			recs := rejections(t, logs.Since(mark))
			if len(recs) != 1 {
				t.Errorf("%s: POST %s logged %v, want one rejection record", name, path, recs)
				continue
			}
			if rec := recs[0]; rec["level"] != "WARN" || rec["procedure"] != procedure || rec["reason"] != tt.reason {
				t.Errorf("%s: POST %s record = %v, want warn with procedure %q and reason %q", name, path, rec, procedure, tt.reason)
			}
			for k := range recs[0] {
				if !slices.Contains([]string{"time", "level", "msg", "component", "version", "procedure", "reason"}, k) {
					t.Errorf("%s: rejection record carries %q: %v", name, k, recs[0])
				}
			}
		}
	}
	if _, _, n := seen.get(); n != 0 {
		t.Fatalf("rejected requests reached the handler %d times", n)
	}

	mark := logs.Len()
	valid := internalauth.Issue([]byte(internalKey), "gateway", "example", "5", now)
	if code, body := request(t, client, r.base+echo, valid); code != http.StatusOK || body != "echo" {
		t.Errorf("signed POST = %d %s", code, body)
	}
	if c, ok, _ := seen.get(); !ok || c != (internalauth.Caller{Issuer: "gateway", Subject: "5"}) {
		t.Errorf("handler saw caller %+v, %v", c, ok)
	}
	if code, body := request(t, client, r.base+"/boom", valid); code != http.StatusInternalServerError ||
		body != `{"detail":{"error":"internal_error"}}` {
		t.Errorf("signed panicking request = %d %s", code, body)
	}
	if recs := rejections(t, logs.Since(mark)); len(recs) != 0 {
		t.Errorf("signed requests were logged as rejected calls: %v", recs)
	}

	client.CloseIdleConnections()
	if code := r.stop(t, 10*time.Second); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	out := logs.Since(r.mark)
	if strings.Contains(out, valid) || strings.Contains(out, internalKey) {
		t.Errorf("log leaks the assertion or the key: %s", out)
	}
	for name, tt := range rejected {
		if tt.assertion != "" && strings.Contains(out, tt.assertion) {
			t.Errorf("log leaks the rejected assertion %q: %s", name, out)
		}
	}
}
