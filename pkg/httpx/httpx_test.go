package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"

	"example.com/acme/pkg/httpx"
	"example.com/acme/pkg/observability"
)

func assertJSON(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	if rec.Code != status {
		t.Errorf("status = %d, want %d", rec.Code, status)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != body {
		t.Errorf("body = %s, want %s", got, body)
	}
}

func TestJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.JSON(rec, http.StatusCreated, map[string]any{"a": 1})
	assertJSON(t, rec, http.StatusCreated, `{"a":1}`)
}

func TestJSONMarshalFailure(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.JSON(rec, http.StatusOK, map[string]any{"ch": make(chan int)})
	assertJSON(t, rec, http.StatusInternalServerError, `{"detail":{"error":"internal_error"}}`)
}

func TestError(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.Error(rec, http.StatusServiceUnavailable, httpx.CodeNotReady)
	assertJSON(t, rec, http.StatusServiceUnavailable, `{"detail":{"error":"not_ready"}}`)
}

func TestOK(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.OK(rec)
	assertJSON(t, rec, http.StatusOK, `{"status":"ok"}`)
}

func TestNotFound(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.NotFound(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/nope", nil))
	assertJSON(t, rec, http.StatusNotFound, `{"detail":{"error":"not_found"}}`)
}

func TestErrorCodes(t *testing.T) {
	codes := map[string]string{
		httpx.CodeNotFound:         "not_found",
		httpx.CodeMethodNotAllowed: "method_not_allowed",
		httpx.CodeNotReady:         "not_ready",
		httpx.CodeInternalError:    "internal_error",
	}
	for got, want := range codes {
		if got != want {
			t.Errorf("code = %q, want %q", got, want)
		}
	}
}

func TestMethod(t *testing.T) {
	ok := func(w http.ResponseWriter, _ *http.Request) { httpx.OK(w) }
	tests := []struct {
		allowed, method string
		wantStatus      int
		wantAllow       string
	}{
		{http.MethodGet, http.MethodGet, http.StatusOK, ""},
		{http.MethodGet, http.MethodHead, http.StatusOK, ""},
		{http.MethodGet, http.MethodPost, http.StatusMethodNotAllowed, "GET, HEAD"},
		{http.MethodGet, http.MethodDelete, http.StatusMethodNotAllowed, "GET, HEAD"},
		{http.MethodPost, http.MethodPost, http.StatusOK, ""},
		{http.MethodPost, http.MethodHead, http.StatusMethodNotAllowed, "POST"},
		{http.MethodPost, http.MethodGet, http.StatusMethodNotAllowed, "POST"},
	}
	for _, tt := range tests {
		t.Run(tt.allowed+"/"+tt.method, func(t *testing.T) {
			rec := httptest.NewRecorder()
			httpx.Method(tt.allowed, ok)(rec, httptest.NewRequestWithContext(context.Background(), tt.method, "/x", nil))
			if tt.wantStatus == http.StatusOK {
				assertJSON(t, rec, http.StatusOK, `{"status":"ok"}`)
				return
			}
			assertJSON(t, rec, http.StatusMethodNotAllowed, `{"detail":{"error":"method_not_allowed"}}`)
			if allow := rec.Header().Get("Allow"); allow != tt.wantAllow {
				t.Errorf("Allow = %q, want %q", allow, tt.wantAllow)
			}
		})
	}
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

func records(t *testing.T, s string) []map[string]any {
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

const panicText = "secret-panic-detail at 10.1.2.3:5432"

func panicky() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/panic", func(http.ResponseWriter, *http.Request) {
		panic(panicText)
	})
	mux.HandleFunc("/ok", func(w http.ResponseWriter, _ *http.Request) {
		httpx.OK(w)
	})
	return mux
}

func TestRecover(t *testing.T) {
	var logs syncBuffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	srv := httptest.NewServer(httpx.Recover(logger, panicky()))
	t.Cleanup(srv.Close)

	for range 2 {
		status, header, body := get(t, srv.URL+"/panic")
		if status != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", status)
		}
		if ct := header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q", ct)
		}
		if body != `{"detail":{"error":"internal_error"}}` {
			t.Errorf("body = %s", body)
		}
		if strings.Contains(body, "secret-panic-detail") || strings.Contains(body, "goroutine") {
			t.Errorf("body leaks internals: %s", body)
		}
	}

	if status, _, body := get(t, srv.URL+"/ok"); status != http.StatusOK || body != `{"status":"ok"}` {
		t.Errorf("server did not keep serving: %d %s", status, body)
	}

	recs := records(t, logs.String())
	var panics int
	for _, r := range recs {
		if r["msg"] != "http handler panic" {
			continue
		}
		panics++
		if r["level"] != "ERROR" {
			t.Errorf("panic record level = %v, want ERROR", r["level"])
		}
		if r["panic"] != panicText || r["path"] != "/panic" || r["method"] != http.MethodGet {
			t.Errorf("panic record = %v", r)
		}
		if s, _ := r["stack"].(string); s == "" {
			t.Error("panic record has no stack")
		}
	}
	if panics != 2 {
		t.Errorf("logged %d panics, want 2; logs: %s", panics, logs.String())
	}
}

func TestRecoverRepanicsAbortHandler(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	h := httpx.Recover(logger, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer func() {
		if rec := recover(); rec != http.ErrAbortHandler { //nolint:errorlint // identity check of the re-panicked sentinel
			t.Errorf("recovered %v, want http.ErrAbortHandler", rec)
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	t.Error("ErrAbortHandler was swallowed")
}

func TestRecoverWithoutPanicPassesThrough(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	rec := httptest.NewRecorder()
	httpx.Recover(logger, panicky()).ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/ok", nil))
	assertJSON(t, rec, http.StatusOK, `{"status":"ok"}`)
}

type eventRecorder struct {
	mu     sync.Mutex
	events []*sentry.Event
}

func (r *eventRecorder) Flush(time.Duration) bool              { return true }
func (r *eventRecorder) FlushWithContext(context.Context) bool { return true }
func (r *eventRecorder) Configure(sentry.ClientOptions)        {}
func (r *eventRecorder) Close()                                {}
func (r *eventRecorder) SendEvent(e *sentry.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *eventRecorder) all() []*sentry.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*sentry.Event(nil), r.events...)
}

func TestRecoverPanicBecomesSentryEvent(t *testing.T) {
	transport := &eventRecorder{}
	opts := observability.Options{
		Component: "gateway",
		Version:   "v1",
		Env:       "dev",
		SentryDSN: "https://public@sentry.example.com/1",
		Writer:    io.Discard,
	}
	clientOpts := observability.ClientOptions(opts)
	clientOpts.Transport = transport
	client, err := sentry.NewClient(clientOpts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(client.Close)
	logger := observability.NewLogger(opts, sentry.NewHub(client, sentry.NewScope()))

	rec := httptest.NewRecorder()
	httpx.Recover(logger, panicky()).ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/panic?token=abc", nil))
	assertJSON(t, rec, http.StatusInternalServerError, `{"detail":{"error":"internal_error"}}`)

	events := transport.all()
	if len(events) != 1 {
		t.Fatalf("captured %d events, want 1", len(events))
	}
	if events[0].Message != "http handler panic" || events[0].Level != sentry.LevelError {
		t.Errorf("event = %q level %q", events[0].Message, events[0].Level)
	}
	extra := events[0].Contexts["extra"]
	if extra["panic"] != panicText || extra["path"] != "/panic" {
		t.Errorf("event extra = %v", extra)
	}
}

func get(t *testing.T, url string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, strings.TrimSpace(string(b))
}

func TestRecoverCommitted(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start func(http.ResponseWriter)
		body  string
	}{
		{"header", func(w http.ResponseWriter) { w.WriteHeader(http.StatusAccepted) }, ""},
		{"switch", func(w http.ResponseWriter) { w.WriteHeader(http.StatusSwitchingProtocols) }, ""},
		{"write", func(w http.ResponseWriter) { _, _ = io.WriteString(w, "partial") }, "partial"},
		{"json", httpx.OK, `{"status":"ok"}`},
		{"flush", func(w http.ResponseWriter) { w.(http.Flusher).Flush() }, ""},
		{"controller", func(w http.ResponseWriter) {
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Fatal(err)
			}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs syncBuffer
			rec := httptest.NewRecorder()
			handler := httpx.Recover(slog.New(slog.NewJSONHandler(&logs, nil)), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				tc.start(w)
				panic(panicText)
			}))
			got := servePanic(handler, rec)
			if got != http.ErrAbortHandler { //nolint:errorlint // net/http compares the sentinel by identity
				t.Errorf("expected abort after response started, got %v", got)
			}
			if rec.Body.String() != tc.body {
				t.Errorf("body = %q, want %q", rec.Body.String(), tc.body)
			}
			if entries := records(t, logs.String()); len(entries) != 1 || entries[0]["msg"] != "http handler panic" {
				t.Errorf("panic logs = %v", entries)
			}
		})
	}
}

func servePanic(h http.Handler, w http.ResponseWriter) (caught any) {
	defer func() { caught = recover() }()
	h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	return nil
}

func TestRecoverEarlyHints(t *testing.T) {
	srv := httptest.NewServer(httpx.Recover(slog.New(slog.DiscardHandler), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		panic(panicText)
	})))
	t.Cleanup(srv.Close)
	status, _, body := get(t, srv.URL)
	if status != http.StatusInternalServerError || body != `{"detail":{"error":"internal_error"}}` {
		t.Errorf("after early hints got %d %q", status, body)
	}
}

func TestRecoverStream(t *testing.T) {
	for _, proto := range []int{1, 2} {
		t.Run(fmt.Sprintf("HTTP%d", proto), func(t *testing.T) {
			release := make(chan struct{})
			h := httpx.Recover(slog.New(slog.DiscardHandler), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, hijacker := w.(http.Hijacker)
				_, pusher := w.(http.Pusher)
				if hijacker != (proto == 1) || pusher != (proto == 2) {
					t.Errorf("unexpected interfaces: Hijacker=%t Pusher=%t", hijacker, pusher)
				}
				_, _ = io.WriteString(w, "partial")
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Error(err)
				}
				select {
				case <-release:
					panic(panicText)
				case <-r.Context().Done():
				}
			}))
			srv := httptest.NewUnstartedServer(h)
			srv.EnableHTTP2 = proto == 2
			srv.StartTLS()
			t.Cleanup(srv.Close)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			close(release)
			body, err := io.ReadAll(resp.Body)
			if resp.ProtoMajor != proto || string(body) != "partial" || err == nil || ctx.Err() != nil {
				t.Errorf("got %s body %q, read error %v, context %v", resp.Proto, body, err, ctx.Err())
			}
		})
	}
}

func TestRecoverUnsupportedFlush(t *testing.T) {
	rec := httptest.NewRecorder()
	plain := struct{ http.ResponseWriter }{rec}
	h := httpx.Recover(slog.New(slog.DiscardHandler), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, ok := w.(http.Flusher); ok {
			t.Error("unexpected Flusher")
		}
		if err := http.NewResponseController(w).Flush(); !errors.Is(err, http.ErrNotSupported) {
			t.Errorf("Flush: %v", err)
		}
		panic(panicText)
	}))
	h.ServeHTTP(plain, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	assertJSON(t, rec, http.StatusInternalServerError, `{"detail":{"error":"internal_error"}}`)
}
