package observability_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"

	"example.com/acme/pkg/observability"
)

const testDSN = "https://public@sentry.example.com/1"

// slog stamps records with time.Now() in the host zone. On a UTC host (CI)
// an unconverted timestamp already ends in "Z", so the UTC checks below
// would pass without NewLogger converting anything. A non-UTC local zone,
// set before any test goroutine starts, makes them hold on every host.
func TestMain(m *testing.M) {
	time.Local = time.FixedZone("UTC+3", 3*60*60)
	os.Exit(m.Run())
}

type fakeTransport struct {
	mu     sync.Mutex
	events []*sentry.Event
}

func (f *fakeTransport) Flush(time.Duration) bool              { return true }
func (f *fakeTransport) FlushWithContext(context.Context) bool { return true }
func (f *fakeTransport) Configure(sentry.ClientOptions)        {}
func (f *fakeTransport) Close()                                {}
func (f *fakeTransport) SendEvent(e *sentry.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, e)
}

func (f *fakeTransport) all() []*sentry.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*sentry.Event(nil), f.events...)
}

func testOptions(w *bytes.Buffer) observability.Options {
	return observability.Options{
		Component: "alpha",
		Version:   "v1.2.3",
		Env:       "prod",
		Level:     slog.LevelInfo,
		SentryDSN: testDSN,
		Writer:    w,
	}
}

func newHub(t *testing.T, opts observability.Options) (*sentry.Hub, *fakeTransport) {
	t.Helper()
	transport := &fakeTransport{}
	clientOpts := observability.ClientOptions(opts)
	clientOpts.Transport = transport
	client, err := sentry.NewClient(clientOpts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(client.Close)
	return sentry.NewHub(client, sentry.NewScope()), transport
}

func decodeLines(t *testing.T, s string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestNewLoggerJSON(t *testing.T) {
	var buf bytes.Buffer
	opts := testOptions(&buf)
	logger := observability.NewLogger(opts, nil)

	logger.Info("hello", slog.String("key", "value"))
	logger.With(slog.Int("n", 7)).Warn("careful")

	recs := decodeLines(t, buf.String())
	if len(recs) != 2 {
		t.Fatalf("got %d records, want 2: %s", len(recs), buf.String())
	}
	for _, r := range recs {
		if r["component"] != "alpha" {
			t.Errorf("component = %v, want alpha", r["component"])
		}
		if r["version"] != "v1.2.3" {
			t.Errorf("version = %v, want v1.2.3", r["version"])
		}
		ts, _ := r["time"].(string)
		parsed, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			t.Errorf("time %q: %v", ts, err)
		} else if _, offset := parsed.Zone(); offset != 0 || !strings.HasSuffix(ts, "Z") {
			t.Errorf("time %q is not UTC", ts)
		}
	}
	if recs[0]["msg"] != "hello" || recs[0]["level"] != "INFO" || recs[0]["key"] != "value" {
		t.Errorf("first record = %v", recs[0])
	}
	if recs[1]["msg"] != "careful" || recs[1]["level"] != "WARN" || recs[1]["n"] != float64(7) {
		t.Errorf("second record = %v", recs[1])
	}
}

func TestNewLoggerLevel(t *testing.T) {
	var buf bytes.Buffer
	opts := testOptions(&buf)
	opts.Level = slog.LevelWarn
	logger := observability.NewLogger(opts, nil)

	logger.Debug("debug")
	logger.Info("info")
	logger.Warn("warn")
	logger.Error("error")

	recs := decodeLines(t, buf.String())
	var msgs []string
	for _, r := range recs {
		msgs = append(msgs, r["msg"].(string))
	}
	if strings.Join(msgs, ",") != "warn,error" {
		t.Errorf("records = %v, want warn,error", msgs)
	}
}

func TestErrorRecordsBecomeEvents(t *testing.T) {
	var buf bytes.Buffer
	opts := testOptions(&buf)
	hub, transport := newHub(t, opts)
	logger := observability.NewLogger(opts, hub)

	logger.Info("not an event")
	logger.Warn("not an event either")
	logger.Error("database failed",
		slog.String("op", "ping"),
		slog.Any("error", errors.New("connection refused")),
		slog.Duration("took", 1500*time.Millisecond),
		slog.Time("at", time.Date(2026, 1, 2, 6, 4, 5, 0, time.FixedZone("MSK", 3*3600))),
		slog.Int("attempt", 3),
		slog.Group("req", slog.String("method", "GET"), slog.Group("inner", slog.Bool("ok", false))),
		slog.Group("empty"),
	)

	events := transport.all()
	if len(events) != 1 {
		t.Fatalf("captured %d events, want 1", len(events))
	}
	ev := events[0]
	if ev.Message != "database failed" {
		t.Errorf("message = %q", ev.Message)
	}
	if ev.Level != sentry.LevelError {
		t.Errorf("level = %q, want error", ev.Level)
	}
	if ev.Release != "v1.2.3" {
		t.Errorf("release = %q, want v1.2.3", ev.Release)
	}
	if ev.Environment != "prod" {
		t.Errorf("environment = %q, want prod", ev.Environment)
	}
	if len(ev.Tags) != 1 || ev.Tags["component"] != "alpha" {
		t.Errorf("tags = %v, want only component=alpha", ev.Tags)
	}
	extra := ev.Contexts["extra"]
	if extra == nil {
		t.Fatalf("event has no extra context: %v", ev.Contexts)
	}
	want := map[string]any{
		"op":      "ping",
		"error":   "connection refused",
		"took":    "1.5s",
		"at":      "2026-01-02T03:04:05Z",
		"attempt": int64(3),
	}
	for k, v := range want {
		if extra[k] != v {
			t.Errorf("extra[%q] = %#v, want %#v", k, extra[k], v)
		}
	}
	req, ok := extra["req"].(map[string]any)
	if !ok || req["method"] != "GET" {
		t.Errorf("extra[req] = %#v", extra["req"])
	} else if inner, ok := req["inner"].(map[string]any); !ok || inner["ok"] != false {
		t.Errorf("extra[req][inner] = %#v", req["inner"])
	}
	if _, ok := extra["empty"]; ok {
		t.Errorf("empty group should be skipped: %#v", extra)
	}

	if recs := decodeLines(t, buf.String()); len(recs) != 3 {
		t.Errorf("logger wrote %d records, want 3", len(recs))
	}
}

func TestEventCarriesLoggerAttrsAndGroups(t *testing.T) {
	var buf bytes.Buffer
	opts := testOptions(&buf)
	hub, transport := newHub(t, opts)
	logger := observability.NewLogger(opts, hub).
		With(slog.String("request_id", "r-1")).
		WithGroup("").
		WithGroup("http").
		With(slog.String("path", "/x"))

	logger.Error("boom", slog.Int("status", 500))

	events := transport.all()
	if len(events) != 1 {
		t.Fatalf("captured %d events, want 1", len(events))
	}
	extra := events[0].Contexts["extra"]
	if extra["request_id"] != "r-1" {
		t.Errorf("extra[request_id] = %#v", extra["request_id"])
	}
	group, ok := extra["http"].(map[string]any)
	if !ok || group["path"] != "/x" || group["status"] != int64(500) {
		t.Errorf("extra[http] = %#v", extra["http"])
	}

	recs := decodeLines(t, buf.String())
	if len(recs) != 1 {
		t.Fatalf("got %d records", len(recs))
	}
	if g, ok := recs[0]["http"].(map[string]any); !ok || g["path"] != "/x" {
		t.Errorf("JSON record lost the group: %v", recs[0])
	}
}

func TestEventWithoutAttrsHasNoExtra(t *testing.T) {
	var buf bytes.Buffer
	opts := testOptions(&buf)
	hub, transport := newHub(t, opts)
	observability.NewLogger(opts, hub).Error("bare")

	events := transport.all()
	if len(events) != 1 {
		t.Fatalf("captured %d events, want 1", len(events))
	}
	if _, ok := events[0].Contexts["extra"]; ok {
		t.Errorf("unexpected extra context: %v", events[0].Contexts["extra"])
	}
}

func TestEventsAreScrubbedEndToEnd(t *testing.T) {
	var buf bytes.Buffer
	opts := testOptions(&buf)
	hub, transport := newHub(t, opts)
	scope := hub.Scope()
	scope.SetTag("tenant", "acme")
	scope.SetUser(sentry.User{ID: "42", Email: "user@example.com", IPAddress: "1.2.3.4"})
	hub.AddBreadcrumb(&sentry.Breadcrumb{
		Category: "http",
		Data: map[string]any{
			"url":        "https://api.example.com/v1/posts?token=abc",
			"http.query": "token=abc",
			"method":     "GET",
		},
	}, nil)

	observability.NewLogger(opts, hub).Error("failed")

	events := transport.all()
	if len(events) != 1 {
		t.Fatalf("captured %d events, want 1", len(events))
	}
	ev := events[0]
	if len(ev.Tags) != 1 || ev.Tags["component"] != "alpha" {
		t.Errorf("tags = %v, want only component", ev.Tags)
	}
	if !userIsEmpty(ev.User) {
		t.Errorf("user = %+v, want empty", ev.User)
	}
	if len(ev.Breadcrumbs) != 1 {
		t.Fatalf("breadcrumbs = %v", ev.Breadcrumbs)
	}
	data := ev.Breadcrumbs[0].Data
	if _, ok := data["http.query"]; ok {
		t.Errorf("breadcrumb keeps http.query: %v", data)
	}
	if data["url"] != "https://api.example.com/v1/posts" {
		t.Errorf("breadcrumb url = %v", data["url"])
	}
	if data["method"] != "GET" {
		t.Errorf("breadcrumb lost unrelated data: %v", data)
	}
}

func userIsEmpty(u sentry.User) bool {
	return u.ID == "" && u.Email == "" && u.IPAddress == "" && u.Username == "" && u.Name == "" && len(u.Data) == 0
}

func TestClientOptions(t *testing.T) {
	opts := testOptions(nil)
	co := observability.ClientOptions(opts)
	if co.Dsn != testDSN {
		t.Errorf("Dsn = %q", co.Dsn)
	}
	if co.Release != "v1.2.3" {
		t.Errorf("Release = %q", co.Release)
	}
	if co.Environment != "prod" {
		t.Errorf("Environment = %q", co.Environment)
	}
	if co.SendDefaultPII { //nolint:staticcheck // the deprecated field must stay off (B9)
		t.Error("SendDefaultPII is enabled")
	}
	if co.EnableTracing || co.TracesSampleRate != 0 || co.TracesSampler != nil {
		t.Errorf("tracing is enabled: EnableTracing=%v TracesSampleRate=%v", co.EnableTracing, co.TracesSampleRate)
	}
	if co.BeforeSend == nil || co.BeforeBreadcrumb == nil {
		t.Fatal("BeforeSend and BeforeBreadcrumb must be set")
	}
}

func TestBeforeSendScrubsEvent(t *testing.T) {
	co := observability.ClientOptions(testOptions(nil))
	headers := map[string]string{
		"Accept":                          "application/json",
		"User-Agent":                      "test",
		"Cookie":                          "session=s",
		"Set-Cookie":                      "session=s",
		"Authorization":                   "Bearer t",
		"Proxy-Authorization":             "Basic p",
		"X-Telegram-Bot-Api-Secret-Token": "tg",
		"X-Forwarded-For":                 "1.2.3.4",
		"X-Real-IP":                       "1.2.3.4",
		"authorization":                   "lowercase",
		"x-real-ip":                       "lowercase",
	}
	event := &sentry.Event{
		Message: "m",
		Tags:    map[string]string{"component": "other", "user_id": "42", "path": "/x"},
		User:    sentry.User{ID: "42", Email: "user@example.com", IPAddress: "1.2.3.4", Username: "u"},
		Request: &sentry.Request{
			URL:         "https://api.example.com/api/posts?token=abc&x=1",
			Method:      "POST",
			Data:        `{"password":"p"}`,
			QueryString: "token=abc&x=1",
			Cookies:     "session=s",
			Headers:     headers,
		},
		Breadcrumbs: []*sentry.Breadcrumb{
			{Data: map[string]any{"url": "http://h/p?q=1", "http.query": "q=1"}},
			{Message: "no data"},
		},
	}

	out := co.BeforeSend(event, &sentry.EventHint{})
	if out == nil {
		t.Fatal("BeforeSend dropped the event")
	}
	if len(out.Tags) != 1 || out.Tags["component"] != "alpha" {
		t.Errorf("tags = %v, want only component=alpha", out.Tags)
	}
	if !userIsEmpty(out.User) {
		t.Errorf("user = %+v, want empty", out.User)
	}
	req := out.Request
	if req.Data != "" || req.Cookies != "" || req.QueryString != "" {
		t.Errorf("request keeps body/cookies/query: %+v", req)
	}
	if req.URL != "https://api.example.com/api/posts" {
		t.Errorf("request URL = %q", req.URL)
	}
	if req.Method != http.MethodPost {
		t.Errorf("method = %q", req.Method)
	}
	wantHeaders := map[string]string{"Accept": "application/json", "User-Agent": "test"}
	if len(req.Headers) != len(wantHeaders) {
		t.Errorf("headers = %v, want %v", req.Headers, wantHeaders)
	}
	for k, v := range wantHeaders {
		if req.Headers[k] != v {
			t.Errorf("header %s = %q, want %q", k, req.Headers[k], v)
		}
	}
	if _, ok := out.Breadcrumbs[0].Data["http.query"]; ok {
		t.Error("event breadcrumb keeps http.query")
	}
	if out.Breadcrumbs[0].Data["url"] != "http://h/p" {
		t.Errorf("event breadcrumb url = %v", out.Breadcrumbs[0].Data["url"])
	}
}

func TestBeforeSendWithoutRequest(t *testing.T) {
	co := observability.ClientOptions(testOptions(nil))
	out := co.BeforeSend(&sentry.Event{Message: "m"}, nil)
	if out == nil || out.Request != nil {
		t.Fatalf("BeforeSend = %+v", out)
	}
	if out.Tags["component"] != "alpha" {
		t.Errorf("tags = %v", out.Tags)
	}
	if co.BeforeSend(nil, nil) != nil {
		t.Error("BeforeSend(nil) should stay nil")
	}
}

func TestBeforeBreadcrumb(t *testing.T) {
	co := observability.ClientOptions(testOptions(nil))
	tests := []struct {
		name string
		in   *sentry.Breadcrumb
		want map[string]any
	}{
		{
			name: "query dropped and url stripped",
			in:   &sentry.Breadcrumb{Data: map[string]any{"url": "https://h/p?secret=1#frag", "http.query": "secret=1", "status_code": 200}},
			want: map[string]any{"url": "https://h/p", "status_code": 200},
		},
		{
			name: "url without query untouched",
			in:   &sentry.Breadcrumb{Data: map[string]any{"url": "https://h/p"}},
			want: map[string]any{"url": "https://h/p"},
		},
		{
			name: "non-string url untouched",
			in:   &sentry.Breadcrumb{Data: map[string]any{"url": 5}},
			want: map[string]any{"url": 5},
		},
		{
			name: "no data",
			in:   &sentry.Breadcrumb{Message: "m"},
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := co.BeforeBreadcrumb(tt.in, &sentry.BreadcrumbHint{})
			if out == nil {
				t.Fatal("breadcrumb dropped")
			}
			if len(out.Data) != len(tt.want) {
				t.Fatalf("data = %v, want %v", out.Data, tt.want)
			}
			for k, v := range tt.want {
				if out.Data[k] != v {
					t.Errorf("data[%q] = %v, want %v", k, out.Data[k], v)
				}
			}
		})
	}
	if co.BeforeBreadcrumb(nil, nil) != nil {
		t.Error("BeforeBreadcrumb(nil) should stay nil")
	}
}

const fakeURLUserinfo = "user:pass@"

func TestBeforeSendScrubsExtendedRequestFields(t *testing.T) {
	co := observability.ClientOptions(testOptions(nil))
	event := &sentry.Event{
		Message: "m",
		Request: &sentry.Request{
			URL: "https://" + fakeURLUserinfo + "api.example.com/api/posts?token=abc#frag",
			Env: map[string]string{"REMOTE_ADDR": "1.2.3.4", "SECRET": "s"},
			Headers: map[string]string{
				"Accept":         "application/json",
				"User-Agent":     "test",
				"Acme-Assertion": "v1.payload.sig",
				"acme-assertion": "v1.payload2.sig2",
				"Forwarded":      "for=192.0.2.60;proto=http",
				"forwarded":      "for=192.0.2.61",
			},
		},
		Breadcrumbs: []*sentry.Breadcrumb{
			{Data: map[string]any{"url": "https://" + fakeURLUserinfo + "h/p#frag"}},
			{Data: map[string]any{"url": "https://h/p#frag"}},
			{Data: map[string]any{"url": "https://" + fakeURLUserinfo + "h/p?q=1"}},
		},
	}

	out := co.BeforeSend(event, &sentry.EventHint{})
	if out == nil {
		t.Fatal("BeforeSend dropped the event")
	}
	if len(out.Request.Env) != 0 {
		t.Errorf("Request.Env = %v, want cleared", out.Request.Env)
	}
	wantHeaders := map[string]string{"Accept": "application/json", "User-Agent": "test"}
	if len(out.Request.Headers) != len(wantHeaders) {
		t.Errorf("headers = %v, want %v", out.Request.Headers, wantHeaders)
	}
	for k, v := range wantHeaders {
		if out.Request.Headers[k] != v {
			t.Errorf("header %s = %q, want %q", k, out.Request.Headers[k], v)
		}
	}
	if out.Request.URL != "https://api.example.com/api/posts" {
		t.Errorf("Request.URL = %q, want https://api.example.com/api/posts", out.Request.URL)
	}
	wantCrumbs := []string{"https://h/p", "https://h/p", "https://h/p"}
	for i, wantURL := range wantCrumbs {
		if got := out.Breadcrumbs[i].Data["url"]; got != wantURL {
			t.Errorf("breadcrumb[%d] url = %v, want %q", i, got, wantURL)
		}
	}
}

func TestBeforeSendAndBreadcrumbStripURLUserinfoAndFragment(t *testing.T) {
	co := observability.ClientOptions(testOptions(nil))
	urls := map[string]struct {
		in   string
		want string
	}{
		"userinfo and query":          {"https://" + fakeURLUserinfo + "api.example.com/p?token=1", "https://api.example.com/p"},
		"userinfo only":               {"https://" + fakeURLUserinfo + "api.example.com/p", "https://api.example.com/p"},
		"fragment without query":      {"https://api.example.com/p#secret", "https://api.example.com/p"},
		"userinfo and fragment":       {"https://" + fakeURLUserinfo + "api.example.com/p#secret", "https://api.example.com/p"},
		"userinfo query and fragment": {"https://" + fakeURLUserinfo + "api.example.com/p?a=1#secret", "https://api.example.com/p"},
	}
	for name, tt := range urls {
		t.Run(name, func(t *testing.T) {
			ev := co.BeforeSend(&sentry.Event{Request: &sentry.Request{URL: tt.in}}, nil)
			if ev.Request.URL != tt.want {
				t.Errorf("BeforeSend URL = %q, want %q", ev.Request.URL, tt.want)
			}
			bc := co.BeforeBreadcrumb(&sentry.Breadcrumb{Data: map[string]any{"url": tt.in}}, nil)
			if bc.Data["url"] != tt.want {
				t.Errorf("BeforeBreadcrumb url = %v, want %q", bc.Data["url"], tt.want)
			}
		})
	}
}

// initWriter receives the output of the process-wide logger. Init is once per
// process (OPS-6), so the test reads only what it wrote itself and stays
// correct under -count > 1.
var initWriter bytes.Buffer

func TestInitOnceAndNoopWithoutDSN(t *testing.T) {
	mark := initWriter.Len()
	logger, err := observability.Init(observability.Options{
		Component: "foxtrot",
		Version:   "v9",
		Env:       "dev",
		Level:     slog.LevelInfo,
		Writer:    &initWriter,
	})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	if logger == nil {
		t.Fatal("Init returned a nil logger")
	}
	if sentry.CurrentHub().Client().IsEnabled() {
		t.Error("Sentry client enabled without SENTRY_DSN")
	}

	var second bytes.Buffer
	again, err := observability.Init(observability.Options{
		Component: "echo",
		Version:   "v10",
		Env:       "prod",
		Level:     slog.LevelDebug,
		SentryDSN: testDSN,
		Writer:    &second,
	})
	if err != nil {
		t.Fatalf("second Init: %v", err)
	}
	if again != logger {
		t.Error("second Init returned a different logger")
	}
	if sentry.CurrentHub().Client().IsEnabled() {
		t.Error("second Init configured Sentry")
	}

	again.Debug("hidden")
	again.Info("from logger")
	slog.Info("from default")
	if second.Len() != 0 {
		t.Errorf("second writer got output: %s", second.String())
	}
	written := initWriter.String()[mark:]
	recs := decodeLines(t, written)
	if len(recs) != 2 {
		t.Fatalf("got %d records, want 2: %s", len(recs), written)
	}
	for _, r := range recs {
		if r["component"] != "foxtrot" || r["version"] != "v9" {
			t.Errorf("record = %v, want component=foxtrot version=v9", r)
		}
	}
	if recs[1]["msg"] != "from default" {
		t.Errorf("slog default is not the Init logger: %v", recs[1])
	}

	observability.Flush(10 * time.Millisecond)
}
