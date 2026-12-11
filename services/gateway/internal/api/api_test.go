package api_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/grpchealth"

	"example.com/acme/pkg/config"
	"example.com/acme/pkg/service"
	"example.com/acme/pkg/systeminfo"
	"example.com/acme/services/gateway/internal/api"
	"example.com/acme/services/gateway/internal/status"
)

var names = []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel"}

type countingChecker struct {
	calls *atomic.Int32
}

func (c countingChecker) Check(context.Context, *grpchealth.CheckRequest) (*grpchealth.CheckResponse, error) {
	c.calls.Add(1)
	return &grpchealth.CheckResponse{Status: grpchealth.StatusServing}, nil
}

// startUpstream serves the real SystemService handler and a counting health
// checker, as every backend service does.
func startUpstream(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	mux := http.NewServeMux()
	mux.Handle(grpchealth.NewHandler(countingChecker{calls: calls}))
	mux.Handle(systeminfo.NewHandler("upstream"))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, calls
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

func upstreams(url string, overrides map[string]string) []config.Upstream {
	out := make([]config.Upstream, 0, len(names))
	for _, n := range names {
		u := url
		if o, ok := overrides[n]; ok {
			u = o
		}
		out = append(out, config.Upstream{Name: n, URL: u})
	}
	return out
}

func newGateway(t *testing.T, ups []config.Upstream) http.Handler {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	mux := http.NewServeMux()
	api.Register(mux, status.New(&http.Client{}, ups, time.Second, logger))
	return mux
}

func do(h http.Handler, method, path string) *httptest.ResponseRecorder {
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

func TestHealthzDoesNotCallUpstreams(t *testing.T) {
	url, calls := startUpstream(t)
	gw := newGateway(t, upstreams(url, nil))

	assertJSON(t, do(gw, http.MethodGet, "/api/healthz"), http.StatusOK, `{"status":"ok"}`)
	if n := calls.Load(); n != 0 {
		t.Errorf("/api/healthz made %d upstream calls", n)
	}
	if rec := do(gw, http.MethodHead, "/api/healthz"); rec.Code != http.StatusOK {
		t.Errorf("HEAD /api/healthz = %d", rec.Code)
	}
}

type report struct {
	Healthy  bool             `json:"healthy"`
	Services []map[string]any `json:"services"`
}

func decodeReport(t *testing.T, rec *httptest.ResponseRecorder) report {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	var r report
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return r
}

func serviceNames(r report) []string {
	out := make([]string, len(r.Services))
	for i, s := range r.Services {
		out[i], _ = s["name"].(string)
	}
	return out
}

func TestSystemStatusHealthy(t *testing.T) {
	url, calls := startUpstream(t)
	gw := newGateway(t, upstreams(url, nil))

	r := decodeReport(t, do(gw, http.MethodGet, "/api/system/status"))
	if !r.Healthy {
		t.Error("healthy = false, want true")
	}
	if got := serviceNames(r); !slices.Equal(got, names) {
		t.Errorf("services = %v, want %v", got, names)
	}
	for _, s := range r.Services {
		if s["healthy"] != true {
			t.Errorf("%v: healthy = %v", s["name"], s["healthy"])
		}
		if s["version"] != systeminfo.BuildVersion() || s["commit"] != systeminfo.BuildCommit() {
			t.Errorf("%v: version/commit = %v/%v", s["name"], s["version"], s["commit"])
		}
		startedAt, _ := s["started_at"].(string)
		ts, err := time.Parse(time.RFC3339, startedAt)
		if err != nil || !strings.HasSuffix(startedAt, "Z") {
			t.Errorf("%v: started_at %q is not RFC 3339 UTC", s["name"], startedAt)
		} else if !ts.Equal(systeminfo.StartedAt.Truncate(time.Second)) {
			t.Errorf("%v: started_at = %v, want %v", s["name"], ts, systeminfo.StartedAt)
		}
	}
	if n := int(calls.Load()); n != len(names) {
		t.Errorf("health checks = %d, want %d", n, len(names))
	}
}

func TestSystemStatusUnreachableUpstream(t *testing.T) {
	url, _ := startUpstream(t)
	dead := closedURL(t)
	gw := newGateway(t, upstreams(url, map[string]string{"delta": dead}))

	rec := do(gw, http.MethodGet, "/api/system/status")
	r := decodeReport(t, rec)
	if r.Healthy {
		t.Error("healthy = true with an unreachable upstream")
	}
	if got := serviceNames(r); !slices.Equal(got, names) {
		t.Errorf("services = %v, want %v", got, names)
	}
	for _, s := range r.Services {
		wantHealthy := s["name"] != "delta"
		if s["healthy"] != wantHealthy {
			t.Errorf("%v: healthy = %v, want %v", s["name"], s["healthy"], wantHealthy)
		}
		if s["name"] == "delta" {
			if len(s) != 2 {
				t.Errorf("unreachable service has extra fields: %v", s)
			}
		}
	}
	body := rec.Body.String()
	for _, leak := range []string{strings.TrimPrefix(dead, "http://"), strings.TrimPrefix(url, "http://"), "refused", "dial"} {
		if strings.Contains(body, leak) {
			t.Errorf("response leaks %q: %s", leak, body)
		}
	}
}

func TestUnknownAPIPath(t *testing.T) {
	url, _ := startUpstream(t)
	gw := newGateway(t, upstreams(url, nil))
	for _, path := range []string{"/api/", "/api/nope", "/api/system", "/api/system/status/extra", "/api/healthz/x", "/api/v1/posts?x=1"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			t.Run(method+" "+path, func(t *testing.T) {
				assertJSON(t, do(gw, method, path), http.StatusNotFound, `{"detail":{"error":"not_found"}}`)
			})
		}
	}
}

func TestWrongMethod(t *testing.T) {
	url, calls := startUpstream(t)
	gw := newGateway(t, upstreams(url, nil))
	for _, path := range []string{"/api/healthz", "/api/system/status"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
			t.Run(method+" "+path, func(t *testing.T) {
				rec := do(gw, method, path)
				assertJSON(t, rec, http.StatusMethodNotAllowed, `{"detail":{"error":"method_not_allowed"}}`)
				if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
					t.Errorf("Allow = %q, want %q", allow, "GET, HEAD")
				}
			})
		}
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("rejected requests made %d upstream calls", n)
	}
}

func TestRoutes(t *testing.T) {
	url, _ := startUpstream(t)
	mux := http.NewServeMux()
	api.Routes(mux, service.Runtime{
		Config: config.Config{
			Service:         config.Gateway,
			Upstreams:       upstreams(url, nil),
			UpstreamTimeout: time.Second,
		},
		Logger: slog.New(slog.DiscardHandler),
	})
	assertJSON(t, do(mux, http.MethodGet, "/api/healthz"), http.StatusOK, `{"status":"ok"}`)
	r := decodeReport(t, do(mux, http.MethodGet, "/api/system/status"))
	if !r.Healthy || len(r.Services) != len(names) {
		t.Errorf("report = %+v", r)
	}
	assertJSON(t, do(mux, http.MethodGet, "/api/missing"), http.StatusNotFound, `{"detail":{"error":"not_found"}}`)
}

func TestRoutesDoesNotFollowRedirects(t *testing.T) {
	healthyURL, _ := startUpstream(t)

	var targetHits atomic.Int32
	targetMux := http.NewServeMux()
	targetMux.Handle(grpchealth.NewHandler(countingChecker{calls: &atomic.Int32{}}))
	targetMux.Handle(systeminfo.NewHandler("redirect-target"))
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		targetMux.ServeHTTP(w, r)
	}))
	t.Cleanup(targetSrv.Close)

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", targetSrv.URL+"/")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(redirectSrv.Close)

	mux := http.NewServeMux()
	api.Routes(mux, service.Runtime{
		Config: config.Config{
			Service:         config.Gateway,
			Upstreams:       upstreams(healthyURL, map[string]string{"delta": redirectSrv.URL}),
			UpstreamTimeout: time.Second,
		},
		Logger: slog.New(slog.DiscardHandler),
	})

	r := decodeReport(t, do(mux, http.MethodGet, "/api/system/status"))
	if r.Healthy {
		t.Error("healthy = true when upstream returned 302 redirect")
	}
	for _, s := range r.Services {
		wantHealthy := s["name"] != "delta"
		if s["healthy"] != wantHealthy {
			t.Errorf("%v: healthy = %v, want %v", s["name"], s["healthy"], wantHealthy)
		}
		if s["name"] == "delta" && len(s) != 2 {
			t.Errorf("redirecting upstream carried extra fields: %v", s)
		}
	}
	if got := targetHits.Load(); got != 0 {
		t.Errorf("redirect target received %d HTTP requests, want 0 (redirect was followed)", got)
	}
}

func TestRoutesIgnoresProxyEnv(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")

	url, _ := startUpstream(t)
	mux := http.NewServeMux()
	api.Routes(mux, service.Runtime{
		Config: config.Config{
			Service:         config.Gateway,
			Upstreams:       upstreams(url, nil),
			UpstreamTimeout: time.Second,
		},
		Logger: slog.New(slog.DiscardHandler),
	})

	r := decodeReport(t, do(mux, http.MethodGet, "/api/system/status"))
	if !r.Healthy || len(r.Services) != len(names) {
		t.Errorf("report = %+v, want healthy with HTTP_PROXY ignored", r)
	}
}
