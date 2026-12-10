package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/acme/pkg/server"
)

func healthMux(ready server.ReadyFunc) *http.ServeMux {
	mux := http.NewServeMux()
	server.Health(mux, ready)
	return mux
}

func serveHTTP(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), method, path, nil))
	return rec
}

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

func TestHealthzDoesNotTouchDependencies(t *testing.T) {
	var calls atomic.Int32
	mux := healthMux(func(context.Context) error {
		calls.Add(1)
		return errors.New("database is down")
	})
	assertJSON(t, serveHTTP(t, mux, http.MethodGet, "/healthz"), http.StatusOK, `{"status":"ok"}`)
	if n := calls.Load(); n != 0 {
		t.Errorf("healthz called readiness %d times", n)
	}
}

func TestReadyz(t *testing.T) {
	t.Run("ready", func(t *testing.T) {
		mux := healthMux(func(context.Context) error { return nil })
		assertJSON(t, serveHTTP(t, mux, http.MethodGet, "/readyz"), http.StatusOK, `{"status":"ok"}`)
	})

	t.Run("not ready hides the cause", func(t *testing.T) {
		mux := healthMux(func(context.Context) error {
			return errors.New("dial tcp 10.0.0.5:5432: password authentication failed")
		})
		rec := serveHTTP(t, mux, http.MethodGet, "/readyz")
		assertJSON(t, rec, http.StatusServiceUnavailable, `{"detail":{"error":"not_ready"}}`)
	})

	t.Run("follows readiness changes", func(t *testing.T) {
		var down atomic.Bool
		mux := healthMux(func(context.Context) error {
			if down.Load() {
				return errors.New("lost")
			}
			return nil
		})
		assertJSON(t, serveHTTP(t, mux, http.MethodGet, "/readyz"), http.StatusOK, `{"status":"ok"}`)
		down.Store(true)
		assertJSON(t, serveHTTP(t, mux, http.MethodGet, "/readyz"), http.StatusServiceUnavailable, `{"detail":{"error":"not_ready"}}`)
		down.Store(false)
		assertJSON(t, serveHTTP(t, mux, http.MethodGet, "/readyz"), http.StatusOK, `{"status":"ok"}`)
	})

	t.Run("passes the request context", func(t *testing.T) {
		type key struct{}
		var got any
		mux := healthMux(func(ctx context.Context) error {
			got = ctx.Value(key{})
			return nil
		})
		req := httptest.NewRequestWithContext(context.WithValue(context.Background(), key{}, "v"), http.MethodGet, "/readyz", nil)
		mux.ServeHTTP(httptest.NewRecorder(), req)
		if got != "v" {
			t.Errorf("readiness context value = %v, want v", got)
		}
	})
}

func TestHealthWrongMethod(t *testing.T) {
	mux := healthMux(func(context.Context) error { return nil })
	for _, path := range []string{"/healthz", "/readyz"} {
		rec := serveHTTP(t, mux, http.MethodPost, path)
		assertJSON(t, rec, http.StatusMethodNotAllowed, `{"detail":{"error":"method_not_allowed"}}`)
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

func listen(t *testing.T) net.Listener {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	return ln
}

type served struct {
	url    string
	cancel context.CancelFunc
	done   chan error
	logs   *syncBuffer
}

func startServe(t *testing.T, h http.Handler, shutdownTimeout time.Duration) *served {
	t.Helper()
	ln := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	s := &served{url: "http://" + ln.Addr().String(), cancel: cancel, done: make(chan error, 1), logs: &syncBuffer{}}
	logger := slog.New(slog.NewJSONHandler(s.logs, nil))
	go func() { s.done <- server.Serve(ctx, logger, ln, h, shutdownTimeout) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-s.done:
			if err != nil {
				t.Errorf("Serve = %v, want nil", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Serve did not return after cleanup")
		}
	})
	return s
}

func (s *served) wait(t *testing.T, timeout time.Duration) error {
	t.Helper()
	select {
	case err := <-s.done:
		s.done <- err
		return err
	case <-time.After(timeout):
		t.Fatalf("Serve did not return within %v", timeout)
		return nil
	}
}

func doGet(ctx context.Context, client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return client.Do(req)
}

func TestServeH2C(t *testing.T) {
	s := startServe(t, healthMux(func(context.Context) error { return nil }), time.Second)

	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	h2c := &http.Client{Transport: &http.Transport{Protocols: &protocols}}
	t.Cleanup(h2c.CloseIdleConnections)

	resp, err := doGet(context.Background(), h2c, s.url+"/healthz")
	if err != nil {
		t.Fatalf("h2c GET: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.ProtoMajor != 2 {
		t.Errorf("proto = %s, want HTTP/2", resp.Proto)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d", resp.StatusCode)
	}

	resp1, err := doGet(context.Background(), &http.Client{}, s.url+"/healthz")
	if err != nil {
		t.Fatalf("HTTP/1.1 GET: %v", err)
	}
	_ = resp1.Body.Close()
	if resp1.ProtoMajor != 1 || resp1.StatusCode != http.StatusOK {
		t.Errorf("HTTP/1.1 request got %s %d", resp1.Proto, resp1.StatusCode)
	}
}

func TestNewServerProtocols(t *testing.T) {
	srv := server.New(http.NotFoundHandler())
	if srv.Protocols == nil || !srv.Protocols.HTTP1() || !srv.Protocols.UnencryptedHTTP2() {
		t.Errorf("Protocols = %v, want HTTP/1 and unencrypted HTTP/2", srv.Protocols)
	}
	if srv.ReadHeaderTimeout <= 0 {
		t.Error("ReadHeaderTimeout is not set")
	}
}

func TestServeGracefulShutdownWaitsForInFlight(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		_, _ = io.WriteString(w, "done")
	})
	s := startServe(t, mux, 5*time.Second)

	type result struct {
		status int
		body   string
		err    error
	}
	resCh := make(chan result, 1)
	go func() {
		resp, err := doGet(context.Background(), &http.Client{}, s.url+"/slow")
		if err != nil {
			resCh <- result{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		resCh <- result{status: resp.StatusCode, body: string(b), err: err}
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("request never reached the handler")
	}
	s.cancel()

	select {
	case err := <-s.done:
		t.Fatalf("Serve returned %v while a request was in flight", err)
	case <-time.After(200 * time.Millisecond):
	}

	if resp, err := doGet(context.Background(), &http.Client{Timeout: time.Second}, s.url+"/slow"); err == nil {
		_ = resp.Body.Close()
		t.Error("server accepted a new request after shutdown started")
	}

	close(release)
	res := <-resCh
	if res.err != nil {
		t.Fatalf("in-flight request failed: %v", res.err)
	}
	if res.status != http.StatusOK || res.body != "done" {
		t.Errorf("in-flight request got %d %q", res.status, res.body)
	}
	if err := s.wait(t, 5*time.Second); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
}

func TestServeShutdownTimeout(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	mux := http.NewServeMux()
	mux.HandleFunc("/stuck", func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	})
	s := startServe(t, mux, 150*time.Millisecond)

	go func() {
		resp, err := doGet(context.Background(), &http.Client{}, s.url+"/stuck")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("request never reached the handler")
	}

	start := time.Now()
	s.cancel()
	if err := s.wait(t, 3*time.Second); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Errorf("Serve returned after %v, before the shutdown timeout", elapsed)
	}
	if !strings.Contains(s.logs.String(), `"level":"WARN"`) {
		t.Errorf("expected a warn record about the shutdown timeout, logs: %s", s.logs.String())
	}
}

func TestServeIdleShutdown(t *testing.T) {
	s := startServe(t, healthMux(func(context.Context) error { return nil }), time.Second)
	resp, err := doGet(context.Background(), &http.Client{}, s.url+"/healthz")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	_ = resp.Body.Close()

	s.cancel()
	if err := s.wait(t, 2*time.Second); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
	if logs := s.logs.String(); logs != "" {
		t.Errorf("clean shutdown logged: %s", logs)
	}
}

func TestServeReturnsListenerError(t *testing.T) {
	ln := listen(t)
	_ = ln.Close()
	logger := slog.New(slog.DiscardHandler)

	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background(), logger, ln, http.NotFoundHandler(), time.Second) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("Serve on a closed listener returned nil")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve on a closed listener did not return")
	}
}

func TestNewServerIdleTimeout(t *testing.T) {
	srv := server.New(http.NotFoundHandler())
	if srv.IdleTimeout != 60*time.Second {
		t.Errorf("IdleTimeout = %v, want 60s", srv.IdleTimeout)
	}
}

func TestServeRoutesHTTPErrorLogToLogger(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/dup-header", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.WriteHeader(http.StatusCreated)
	})
	s := startServe(t, mux, time.Second)
	resp, err := doGet(context.Background(), &http.Client{}, s.url+"/dup-header")
	if err != nil {
		t.Fatalf("GET /dup-header: %v", err)
	}
	_ = resp.Body.Close()

	s.cancel()
	if err := s.wait(t, 2*time.Second); err != nil {
		t.Fatalf("Serve = %v, want nil", err)
	}

	raw := strings.TrimSpace(s.logs.String())
	if raw == "" {
		t.Fatal("expected net/http ErrorLog output in JSON logger, got empty logs")
	}
	var found bool
	for line := range strings.SplitSeq(raw, "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		msg, _ := rec["msg"].(string)
		if rec["level"] == "WARN" && strings.Contains(msg, "superfluous response.WriteHeader") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected WARN record for superfluous WriteHeader in logs: %s", raw)
	}
}
