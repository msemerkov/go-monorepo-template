package internalauth_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpchealth"
	"google.golang.org/protobuf/types/known/structpb"

	commonv1 "example.com/acme/gen/go/acme/common/v1"
	systemv1 "example.com/acme/gen/go/acme/system/v1"
	"example.com/acme/gen/go/acme/system/v1/systemv1connect"
	"example.com/acme/pkg/internalauth"
	"example.com/acme/pkg/systeminfo"
)

var (
	key      = []byte(strings.Repeat("k", 32))
	otherKey = []byte(strings.Repeat("o", 32))
	now      = time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
)

func fixedNow() time.Time { return now }

// reasons is the fixed set of rejection reasons.
var reasons = []string{"missing", "malformed", "bad_signature", "expired", "too_far_ahead", "wrong_audience"}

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

// jsonLogger writes every level, so any extra record would show up.
func jsonLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func records(t *testing.T, out string) []map[string]any {
	t.Helper()
	var recs []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		recs = append(recs, r)
	}
	return recs
}

// assertRejectionLogged checks that out holds exactly one record: the warn
// about a rejected call, with procedure and reason as its only attributes.
func assertRejectionLogged(t *testing.T, out, procedure, reason string) {
	t.Helper()
	recs := records(t, out)
	if len(recs) != 1 {
		t.Fatalf("records = %v, want exactly one", recs)
	}
	r := recs[0]
	if keys := slices.Sorted(maps.Keys(r)); !slices.Equal(keys, []string{"level", "msg", "procedure", "reason", "time"}) {
		t.Errorf("record keys = %v, want only procedure and reason besides time, level and msg", keys)
	}
	if r["level"] != "WARN" || r["msg"] != "internal call rejected" {
		t.Errorf("record = %v, want warn %q", r, "internal call rejected")
	}
	if r["procedure"] != procedure || r["reason"] != reason {
		t.Errorf("procedure, reason = %v, %v; want %q, %q", r["procedure"], r["reason"], procedure, reason)
	}
}

// signParts signs the raw "v1.<payload>" text, which need not be base64url.
func signParts(k []byte, signed string) string {
	mac := hmac.New(sha256.New, k)
	mac.Write([]byte(signed))
	return signed + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func decodePayload(t *testing.T, assertion string) map[string]any {
	t.Helper()
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		t.Fatalf("assertion %q has %d parts, want 3", assertion, len(parts))
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("payload is not unpadded base64url: %v", err)
	}
	var p map[string]any
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	return p
}

// forge signs an arbitrary payload with key, as a holder of the key could.
func forge(k []byte, payload string) string {
	signed := "v1." + base64.RawURLEncoding.EncodeToString([]byte(payload))
	mac := hmac.New(sha256.New, k)
	mac.Write([]byte(signed))
	return signed + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestIssueFormat(t *testing.T) {
	a := internalauth.Issue(key, "gateway", "example", "42", now)
	if !strings.HasPrefix(a, "v1.") {
		t.Errorf("assertion %q does not start with v1.", a)
	}
	if strings.ContainsAny(a, "=+/") {
		t.Errorf("assertion %q is not unpadded base64url", a)
	}
	parts := strings.Split(a, ".")
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil)); parts[2] != want {
		t.Errorf("signature = %s, want HMAC-SHA256 of v1.<payload> = %s", parts[2], want)
	}
	p := decodePayload(t, a)
	if p["iss"] != "gateway" || p["aud"] != "example" || p["sub"] != "42" {
		t.Errorf("payload = %v", p)
	}
	if exp, _ := p["exp"].(float64); int64(exp) != now.Add(30*time.Second).Unix() {
		t.Errorf("exp = %v, want now+30s = %d", p["exp"], now.Add(30*time.Second).Unix())
	}

	anon := decodePayload(t, internalauth.Issue(key, "gateway", "example", "", now))
	if _, ok := anon["sub"]; ok {
		t.Errorf("anonymous assertion carries sub: %v", anon)
	}
}

func TestVerifyAccepts(t *testing.T) {
	a := internalauth.Issue(key, "gateway", "example", "42", now)
	for _, at := range []time.Time{now, now.Add(29 * time.Second), now.Add(-4 * time.Second)} {
		c, err := internalauth.Verify(key, a, "example", at)
		if err != nil {
			t.Fatalf("Verify at %v: %v", at, err)
		}
		if c != (internalauth.Caller{Issuer: "gateway", Subject: "42"}) {
			t.Errorf("caller = %+v", c)
		}
	}
	c, err := internalauth.Verify(key, internalauth.Issue(key, "gateway", "example", "", now), "example", now)
	if err != nil || c != (internalauth.Caller{Issuer: "gateway"}) {
		t.Errorf("anonymous caller = %+v, %v", c, err)
	}
	// exp up to 35 s ahead covers clock skew between services.
	for _, d := range []time.Duration{34 * time.Second, 35 * time.Second} {
		ahead := forge(key, `{"iss":"gateway","aud":"example","exp":`+unix(now.Add(d))+`}`)
		if _, err := internalauth.Verify(key, ahead, "example", now); err != nil || internalauth.Reason(err) != "" {
			t.Errorf("exp %v ahead rejected: %v (reason %q)", d, err, internalauth.Reason(err))
		}
	}
}

func unix(t time.Time) string {
	b, _ := json.Marshal(t.Unix())
	return string(b)
}

// Every rejection is ErrInvalid and carries the reason of the first failed
// check.
func TestVerifyRejects(t *testing.T) {
	valid := internalauth.Issue(key, "gateway", "example", "42", now)
	parts := strings.Split(valid, ".")
	tests := map[string]struct {
		assertion string
		audience  string
		at        time.Time
		reason    string
	}{
		"empty":                 {assertion: "", audience: "example", at: now, reason: "missing"},
		"two parts":             {assertion: parts[0] + "." + parts[1], audience: "example", at: now, reason: "malformed"},
		"four parts":            {assertion: valid + ".x", audience: "example", at: now, reason: "malformed"},
		"one part":              {assertion: "v1", audience: "example", at: now, reason: "malformed"},
		"other version":         {assertion: "v2." + parts[1] + "." + parts[2], audience: "example", at: now, reason: "malformed"},
		"other key":             {assertion: internalauth.Issue(otherKey, "gateway", "example", "42", now), audience: "example", at: now, reason: "bad_signature"},
		"tampered payload":      {assertion: parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"gateway","aud":"example","exp":9999999999,"sub":"1"}`)) + "." + parts[2], audience: "example", at: now, reason: "bad_signature"},
		"tampered sig":          {assertion: parts[0] + "." + parts[1] + "." + strings.Repeat("A", len(parts[2])), audience: "example", at: now, reason: "bad_signature"},
		"empty sig":             {assertion: parts[0] + "." + parts[1] + ".", audience: "example", at: now, reason: "bad_signature"},
		"sig not base64url":     {assertion: parts[0] + "." + parts[1] + ".!!!", audience: "example", at: now, reason: "malformed"},
		"padded sig":            {assertion: valid + "=", audience: "example", at: now, reason: "malformed"},
		"payload not JSON":      {assertion: forge(key, "not json"), audience: "example", at: now, reason: "malformed"},
		"broken JSON":           {assertion: forge(key, "{"), audience: "example", at: now, reason: "malformed"},
		"JSON array":            {assertion: forge(key, "[]"), audience: "example", at: now, reason: "malformed"},
		"exp of the wrong type": {assertion: forge(key, `{"iss":"gateway","aud":"example","exp":"soon"}`), audience: "example", at: now, reason: "malformed"},
		"payload not base64url": {assertion: signParts(key, "v1.***"), audience: "example", at: now, reason: "malformed"},
		"other audience":        {assertion: valid, audience: "other", at: now, reason: "wrong_audience"},
		"expired":               {assertion: valid, audience: "example", at: now.Add(31 * time.Second), reason: "expired"},
		"exp equals now":        {assertion: valid, audience: "example", at: now.Add(30 * time.Second), reason: "expired"},
		"exp too far ahead":     {assertion: forge(key, `{"iss":"gateway","aud":"example","exp":`+unix(now.Add(36*time.Second))+`}`), audience: "example", at: now, reason: "too_far_ahead"},
		"exp in year 2286":      {assertion: forge(key, `{"iss":"gateway","aud":"example","exp":9999999999}`), audience: "example", at: now, reason: "too_far_ahead"},
		"exp far ahead":         {assertion: forge(key, `{"iss":"gateway","aud":"example","exp":9223372036854775807}`), audience: "example", at: now, reason: "too_far_ahead"},
		"no exp":                {assertion: forge(key, `{"iss":"gateway","aud":"example"}`), audience: "example", at: now, reason: "expired"},
		"no aud":                {assertion: forge(key, `{"iss":"gateway","exp":`+unix(now.Add(10*time.Second))+`}`), audience: "example", at: now, reason: "wrong_audience"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c, err := internalauth.Verify(key, tt.assertion, tt.audience, tt.at)
			if !errors.Is(err, internalauth.ErrInvalid) {
				t.Errorf("Verify = %+v, %v; want ErrInvalid", c, err)
			}
			if c != (internalauth.Caller{}) {
				t.Errorf("rejected assertion gave caller %+v", c)
			}
			if got := internalauth.Reason(err); got != tt.reason {
				t.Errorf("Reason = %q, want %q", got, tt.reason)
			}
		})
	}
}

// When several checks would fail, the first in order names the reason; the
// payload is parsed only after the signature matches.
func TestVerifyReasonFollowsCheckOrder(t *testing.T) {
	past := unix(now.Add(-10 * time.Second))
	soon := unix(now.Add(10 * time.Second))
	later := unix(now.Add(time.Hour))
	otherSig := strings.Split(internalauth.Issue(otherKey, "gateway", "example", "", now), ".")
	tests := map[string]struct {
		assertion string
		reason    string
	}{
		"other version and other key":            {"v2." + otherSig[1] + "." + otherSig[2], "malformed"},
		"sig not base64url and payload not JSON": {"v1." + base64.RawURLEncoding.EncodeToString([]byte("not json")) + ".!!!", "malformed"},
		"other key and payload not base64url":    {signParts(otherKey, "v1.***"), "bad_signature"},
		"other key and payload not JSON":         {forge(otherKey, "not json"), "bad_signature"},
		"other key and broken JSON":              {forge(otherKey, "{"), "bad_signature"},
		"other key and expired":                  {forge(otherKey, `{"iss":"gateway","aud":"example","exp":`+past+`}`), "bad_signature"},
		"other key and too far ahead":            {forge(otherKey, `{"iss":"gateway","aud":"example","exp":`+later+`}`), "bad_signature"},
		"other key and other audience":           {forge(otherKey, `{"iss":"gateway","aud":"other","exp":`+soon+`}`), "bad_signature"},
		"exp of the wrong type and other aud":    {forge(key, `{"iss":"gateway","aud":"other","exp":"soon"}`), "malformed"},
		"expired and other audience":             {forge(key, `{"iss":"gateway","aud":"other","exp":`+past+`}`), "expired"},
		"too far ahead and other audience":       {forge(key, `{"iss":"gateway","aud":"other","exp":`+later+`}`), "too_far_ahead"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := internalauth.Verify(key, tt.assertion, "example", now)
			if !errors.Is(err, internalauth.ErrInvalid) {
				t.Errorf("Verify = %v, want ErrInvalid", err)
			}
			if got := internalauth.Reason(err); got != tt.reason {
				t.Errorf("Reason = %q, want %q", got, tt.reason)
			}
		})
	}
}

func TestReasonOfForeignErrors(t *testing.T) {
	_, accepted := internalauth.Verify(key, internalauth.Issue(key, "gateway", "example", "", now), "example", now)
	for name, err := range map[string]error{
		"nil":              nil,
		"accepted":         accepted,
		"plain":            errors.New("bad_signature"),
		"wrapped plain":    fmt.Errorf("call: %w", errors.New("expired")),
		"bare ErrInvalid":  internalauth.ErrInvalid,
		"connect":          connect.NewError(connect.CodeUnauthenticated, errors.New("missing")),
		"context canceled": context.Canceled,
	} {
		if got := internalauth.Reason(err); got != "" {
			t.Errorf("%s: Reason = %q, want empty", name, got)
		}
	}
}

func TestCodeRejected(t *testing.T) {
	if internalauth.CodeRejected != "internal_auth_rejected" {
		t.Errorf("CodeRejected = %q", internalauth.CodeRejected)
	}
}

type seen struct {
	mu      sync.Mutex
	callers []internalauth.Caller
	found   []bool
}

func (s *seen) record(ctx context.Context) {
	c, ok := internalauth.FromContext(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.callers = append(s.callers, c)
	s.found = append(s.found, ok)
}

func (s *seen) last() (internalauth.Caller, bool, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.callers) == 0 {
		return internalauth.Caller{}, false, 0
	}
	return s.callers[len(s.callers)-1], s.found[len(s.found)-1], len(s.callers)
}

type checker struct{ seen *seen }

func (c checker) Check(ctx context.Context, _ *grpchealth.CheckRequest) (*grpchealth.CheckResponse, error) {
	c.seen.record(ctx)
	return &grpchealth.CheckResponse{Status: grpchealth.StatusServing}, nil
}

const (
	unaryProcedure  = "/acme.example.v1.ExampleService/Ping"
	streamProcedure = "/acme.example.v1.ExampleService/Stream"
)

// server serves a protected unary procedure, a protected server-streaming
// procedure, health, SystemService and a plain route, all behind Middleware
// for audience "example"; Middleware logs into the returned buffer.
func server(t *testing.T, clock func() time.Time) (*httptest.Server, *seen, *syncBuffer) {
	t.Helper()
	s := &seen{}
	logs := &syncBuffer{}
	mux := http.NewServeMux()
	mux.Handle(unaryProcedure, connect.NewUnaryHandler(unaryProcedure,
		func(ctx context.Context, _ *connect.Request[structpb.Struct]) (*connect.Response[structpb.Struct], error) {
			s.record(ctx)
			resp, err := structpb.NewStruct(map[string]any{"ok": true})
			if err != nil {
				return nil, err
			}
			return connect.NewResponse(resp), nil
		}))
	mux.Handle(grpchealth.NewHandler(checker{seen: s}))
	mux.Handle(systeminfo.NewHandler("example"))
	mux.Handle(streamProcedure, connect.NewServerStreamHandler(streamProcedure,
		func(ctx context.Context, _ *connect.Request[structpb.Struct], stream *connect.ServerStream[structpb.Struct]) error {
			s.record(ctx)
			return stream.Send(&structpb.Struct{})
		}))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.record(r.Context())
		_, _ = io.WriteString(w, "reached")
	})
	srv := httptest.NewUnstartedServer(internalauth.Middleware(key, "example", clock, jsonLogger(logs), mux))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv, s, logs
}

func signed(k []byte, audience string, clock func() time.Time) connect.ClientOption {
	return connect.WithInterceptors(internalauth.ClientInterceptor(k, "gateway", audience, clock))
}

func newUnaryClient(srv *httptest.Server, opts ...connect.ClientOption) *connect.Client[structpb.Struct, structpb.Struct] {
	return connect.NewClient[structpb.Struct, structpb.Struct](srv.Client(), srv.URL+unaryProcedure, opts...)
}

func TestMiddlewareAdmitsSignedCalls(t *testing.T) {
	srv, s, logs := server(t, fixedNow)
	client := newUnaryClient(srv, signed(key, "example", fixedNow))

	resp, err := client.CallUnary(context.Background(), connect.NewRequest(&structpb.Struct{}))
	if err != nil || !resp.Msg.AsMap()["ok"].(bool) {
		t.Fatalf("Ping = %v, %v", resp, err)
	}
	c, ok, _ := s.last()
	if !ok || c != (internalauth.Caller{Issuer: "gateway"}) {
		t.Errorf("anonymous call: caller %+v, %v", c, ok)
	}

	ctx := internalauth.WithSubject(context.Background(), "42")
	if _, err := client.CallUnary(ctx, connect.NewRequest(&structpb.Struct{})); err != nil {
		t.Fatalf("Ping on behalf of 42: %v", err)
	}
	if c, ok, _ := s.last(); !ok || c != (internalauth.Caller{Issuer: "gateway", Subject: "42"}) {
		t.Errorf("call on behalf of 42: caller %+v, %v", c, ok)
	}

	grpcClient := newUnaryClient(srv, signed(key, "example", fixedNow), connect.WithGRPC())
	if _, err := grpcClient.CallUnary(ctx, connect.NewRequest(&structpb.Struct{})); err != nil {
		t.Errorf("gRPC Ping: %v", err)
	}
	if out := logs.Since(0); out != "" {
		t.Errorf("admitted calls were logged: %s", out)
	}
}

func TestMiddlewareSignsStreamingCalls(t *testing.T) {
	srv, s, logs := server(t, fixedNow)
	t.Cleanup(func() {
		if out := logs.Since(0); out != "" {
			t.Errorf("admitted streaming calls were logged: %s", out)
		}
	})
	for name, opts := range map[string][]connect.ClientOption{
		"connect": {signed(key, "example", fixedNow)},
		"grpc":    {signed(key, "example", fixedNow), connect.WithGRPC()},
	} {
		t.Run(name, func(t *testing.T) {
			client := connect.NewClient[structpb.Struct, structpb.Struct](srv.Client(), srv.URL+streamProcedure, opts...)
			ctx := internalauth.WithSubject(context.Background(), "9")
			stream, err := client.CallServerStream(ctx, connect.NewRequest(&structpb.Struct{}))
			if err != nil {
				t.Fatalf("CallServerStream: %v", err)
			}
			for stream.Receive() {
			}
			if err := stream.Err(); err != nil {
				t.Fatalf("stream: %v", err)
			}
			_ = stream.Close()
			if c, ok, _ := s.last(); !ok || c != (internalauth.Caller{Issuer: "gateway", Subject: "9"}) {
				t.Errorf("streaming call: caller %+v, %v", c, ok)
			}
		})
	}
}

func TestMiddlewareRejectsUnsignedStreamingCalls(t *testing.T) {
	srv, s, logs := server(t, fixedNow)
	client := connect.NewClient[structpb.Struct, structpb.Struct](srv.Client(), srv.URL+streamProcedure)
	stream, err := client.CallServerStream(context.Background(), connect.NewRequest(&structpb.Struct{}))
	if err == nil {
		for stream.Receive() {
		}
		err = stream.Err()
		_ = stream.Close()
	}
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("unsigned stream: %v, want unauthenticated", err)
	}
	assertRejected(t, err)
	if _, _, n := s.last(); n != 0 {
		t.Errorf("unsigned stream reached the handler %d times", n)
	}
	assertRejectionLogged(t, logs.Since(0), streamProcedure, "missing")
}

// assertRejected checks the answer to a rejected assertion: Connect
// unauthenticated with message and ErrorDetail internal_auth_rejected, without
// context and without the reason.
func assertRejected(t *testing.T, err error) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a Connect error", err)
	}
	if ce.Code() != connect.CodeUnauthenticated || ce.Message() != "internal_auth_rejected" {
		t.Errorf("rejection = %v %q, want unauthenticated %q", ce.Code(), ce.Message(), "internal_auth_rejected")
	}
	details := ce.Details()
	if len(details) != 1 {
		t.Fatalf("details = %v, want exactly one ErrorDetail", details)
	}
	v, verr := details[0].Value()
	if verr != nil {
		t.Fatalf("detail value: %v", verr)
	}
	d, ok := v.(*commonv1.ErrorDetail)
	if !ok {
		t.Fatalf("detail = %T, want acme.common.v1.ErrorDetail", v)
	}
	if d.GetCode() != internalauth.CodeRejected || d.Context != nil {
		t.Errorf("ErrorDetail = %v, want code %q without context", d, internalauth.CodeRejected)
	}
	for _, reason := range reasons {
		if strings.Contains(ce.Error(), reason) || strings.Contains(string(details[0].Bytes()), reason) {
			t.Errorf("rejection carries the reason %q: %v", reason, ce)
		}
	}
}

func TestMiddlewareRejectsBadAssertions(t *testing.T) {
	srv, s, logs := server(t, fixedNow)
	stale := func() time.Time { return now.Add(-time.Minute) }
	ahead := func() time.Time { return now.Add(time.Minute) }
	tests := map[string]struct {
		opts   []connect.ClientOption
		reason string
	}{
		"none":           {nil, "missing"},
		"other key":      {[]connect.ClientOption{signed(otherKey, "example", fixedNow)}, "bad_signature"},
		"other audience": {[]connect.ClientOption{signed(key, "other", fixedNow)}, "wrong_audience"},
		"expired":        {[]connect.ClientOption{signed(key, "example", stale)}, "expired"},
		"too far ahead":  {[]connect.ClientOption{signed(key, "example", ahead)}, "too_far_ahead"},
		"grpc none":      {[]connect.ClientOption{connect.WithGRPC()}, "missing"},
		"grpc other key": {[]connect.ClientOption{signed(otherKey, "example", fixedNow), connect.WithGRPC()}, "bad_signature"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mark := logs.Len()
			client := newUnaryClient(srv, tt.opts...)
			_, err := client.CallUnary(context.Background(), connect.NewRequest(&structpb.Struct{}))
			if connect.CodeOf(err) != connect.CodeUnauthenticated {
				t.Fatalf("code = %v (%v), want unauthenticated", connect.CodeOf(err), err)
			}
			assertRejected(t, err)
			assertRejectionLogged(t, logs.Since(mark), unaryProcedure, tt.reason)
		})
	}
	if _, _, n := s.last(); n != 0 {
		t.Errorf("rejected calls reached the handler %d times", n)
	}
}

func TestMiddlewareRejectsUnknownPathsWith401(t *testing.T) {
	srv, s, logs := server(t, fixedNow)
	const systemLookalike = "/acme.system.v1.SystemServiceX/GetInfo"
	for path, procedure := range map[string]string{
		"/":                             "other",
		"/anything":                     "other",
		"/healthz/x":                    "/healthz/x",
		"/readyz/":                      "other",
		"/healthzz":                     "other",
		"/grpc.health.v1.Health":        "other",
		"/grpc.health.v1.HealthX/Check": "/grpc.health.v1.HealthX/Check",
		systemLookalike:                 systemLookalike,
		unaryProcedure:                  unaryProcedure,
		"/x/healthz":                    "/x/healthz",
	} {
		mark := logs.Len()
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET %s = %d %s, want 401", path, resp.StatusCode, body)
		}
		var e struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(body, &e); err != nil || e.Code != "unauthenticated" {
			t.Errorf("GET %s body = %s, want a Connect unauthenticated error", path, body)
		}
		assertRejectionLogged(t, logs.Since(mark), procedure, "missing")
	}
	if _, _, n := s.last(); n != 0 {
		t.Errorf("unsigned requests reached the handler %d times", n)
	}
}

// reject sends r straight to Middleware for audience "example" and returns the
// answer and the log output.
func reject(t *testing.T, r *http.Request) (*httptest.ResponseRecorder, string) {
	t.Helper()
	logs := &syncBuffer{}
	h := internalauth.Middleware(key, "example", fixedNow, jsonLogger(logs), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a rejected request reached the handler")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
	return rec, logs.Since(0)
}

func unsignedRequest(path, query string) *http.Request {
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "http://example.test/", nil)
	r.URL.Path = path
	r.URL.RawQuery = query
	return r
}

// The record names the path only in the form of a Connect procedure of at most
// 200 bytes, and "other" otherwise.
func TestMiddlewareLogsProcedureForm(t *testing.T) {
	longest := "/" + strings.Repeat("s", 197) + "/m"
	tooLong := "/" + strings.Repeat("s", 198) + "/m"
	if len(longest) != 200 || len(tooLong) != 201 {
		t.Fatalf("path lengths = %d, %d", len(longest), len(tooLong))
	}
	tests := map[string]struct {
		path      string
		procedure string
	}{
		"connect procedure":        {"/acme.example.v1.ExampleService/Ping", "/acme.example.v1.ExampleService/Ping"},
		"unregistered procedure":   {"/acme.other.v1.Ledger/Charge_2", "/acme.other.v1.Ledger/Charge_2"},
		"shortest procedure":       {"/a/b", "/a/b"},
		"200 bytes":                {longest, longest},
		"201 bytes":                {tooLong, "other"},
		"root":                     {"/", "other"},
		"one segment":              {"/anything", "other"},
		"three segments":           {"/acme.example.v1.ExampleService/Ping/x", "other"},
		"trailing slash":           {"/acme.example.v1.ExampleService/Ping/", "other"},
		"empty service":            {"//Ping", "other"},
		"empty method":             {"/acme.example.v1.ExampleService/", "other"},
		"dot in the method":        {"/acme.example.v1.ExampleService/Pi.ng", "other"},
		"hyphen":                   {"/acme.example.v1.Example-Service/Ping", "other"},
		"space":                    {"/acme.example.v1.ExampleService/Pi ng", "other"},
		"newline inside":           {"/acme.example.v1.ExampleService/Ping\n{\"level\":\"ERROR\"}", "other"},
		"trailing newline":         {"/acme.example.v1.ExampleService/Ping\n", "other"},
		"NUL":                      {"/acme.example.v1.ExampleService/Ping\x00", "other"},
		"quote":                    {"/acme.example.v1.ExampleService/Ping\"", "other"},
		"non-ASCII letter":         {"/acme.example.v1.ExampleService/Pоng", "other"},
		"percent sign":             {"/acme.example.v1.ExampleService/Ping%41", "other"},
		"no leading slash":         {"acme.example.v1.ExampleService/Ping", "other"},
		"backslash":                {"/acme.example.v1.ExampleService\\Ping", "other"},
		"long non-procedure path":  {"/" + strings.Repeat("x-", 150), "other"},
		"plain HTTP route":         {"/api/v1/items", "other"},
		"open path lookalike":      {"/healthz/x", "/healthz/x"},
		"procedure under a prefix": {"/prefix/acme.example.v1.ExampleService/Ping", "other"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, out := reject(t, unsignedRequest(tt.path, ""))
			assertRejectionLogged(t, out, tt.procedure, "missing")
		})
	}
}

// The query is not part of the path and never reaches the record.
func TestMiddlewareLogDropsQuery(t *testing.T) {
	const procedure = unaryProcedure
	for _, query := range []string{"q=query-marker-0451", "query-marker-0451", "a=1&b=query-marker-0451"} {
		_, out := reject(t, unsignedRequest(procedure, query))
		assertRejectionLogged(t, out, procedure, "missing")
		if strings.Contains(out, "query-marker-0451") || strings.Contains(out, "?") {
			t.Errorf("query %q reached the log: %s", query, out)
		}
	}
}

// Neither the assertion, its unverified fields, the path outside the
// procedure form nor the caller's address reach the record or the answer.
func TestMiddlewareLogKeepsCallerInputOut(t *testing.T) {
	soon := unix(now.Add(10 * time.Second))
	fields := func(aud, exp string) string {
		return `{"iss":"iss-marker-0451","aud":"` + aud + `","exp":` + exp + `,"sub":"sub-marker-0451"}`
	}
	tests := map[string]struct {
		assertion string
		reason    string
	}{
		"malformed":            {"v2.hdr-marker-0451.sig-marker-0451", "malformed"},
		"payload not JSON":     {forge(key, "payload-marker-0451"), "malformed"},
		"bad signature":        {forge(otherKey, fields("example", soon)), "bad_signature"},
		"expired":              {forge(key, fields("example", unix(now.Add(-time.Second)))), "expired"},
		"too far ahead":        {forge(key, fields("example", unix(now.Add(time.Hour)))), "too_far_ahead"},
		"wrong audience":       {forge(key, fields("aud-marker-0451", soon)), "wrong_audience"},
		"marker as the header": {"hdr-marker-0451", "malformed"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := unsignedRequest("/path-marker-0451", "q=query-marker-0451")
			r.Header.Set(internalauth.Header, tt.assertion)
			r.Header.Set("X-Forwarded-For", "198.51.100.23")
			r.Header.Set("User-Agent", "agent-marker-0451")
			r.RemoteAddr = "192.0.2.77:41234"
			rec, out := reject(t, r)
			assertRejectionLogged(t, out, "other", tt.reason)
			body := rec.Body.String()
			for _, leak := range []string{tt.assertion, "marker-0451", "192.0.2.77", "198.51.100.23"} {
				if strings.Contains(out, leak) {
					t.Errorf("log carries %q: %s", leak, out)
				}
				if strings.Contains(body, leak) {
					t.Errorf("answer carries %q: %s", leak, body)
				}
			}
			for _, reason := range reasons {
				if strings.Contains(body, reason) {
					t.Errorf("answer carries the reason %q: %s", reason, body)
				}
			}
		})
	}
}

func TestMiddlewareKeepsHealthAndSystemOpen(t *testing.T) {
	srv, s, logs := server(t, fixedNow)
	t.Cleanup(func() {
		if out := logs.Since(0); out != "" {
			t.Errorf("open paths were logged: %s", out)
		}
	})
	for _, path := range []string{"/healthz", "/readyz"} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(body) != "reached" {
			t.Errorf("GET %s = %d %s", path, resp.StatusCode, body)
		}
	}
	for _, opts := range [][]connect.ClientOption{nil, {connect.WithGRPC()}} {
		health, err := grpchealth.NewClient(srv.Client(), srv.URL, opts...).Check(context.Background(), &grpchealth.CheckRequest{})
		if err != nil || health.Status != grpchealth.StatusServing {
			t.Errorf("unsigned Health/Check = %v, %v", health, err)
		}
		info, err := systemv1connect.NewSystemServiceClient(srv.Client(), srv.URL, opts...).
			GetInfo(context.Background(), connect.NewRequest(&systemv1.GetInfoRequest{}))
		if err != nil || info.Msg.GetService() != "example" {
			t.Errorf("unsigned SystemService/GetInfo = %v, %v", info, err)
		}
	}
	if c, ok, n := s.last(); n == 0 || ok || c != (internalauth.Caller{}) {
		t.Errorf("open paths got caller %+v, %v after %d calls", c, ok, n)
	}
}

func TestMiddlewareUsesItsClock(t *testing.T) {
	var mu sync.Mutex
	current := now
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return current
	}
	srv, _, logs := server(t, clock)
	client := newUnaryClient(srv, signed(key, "example", fixedNow))
	if _, err := client.CallUnary(context.Background(), connect.NewRequest(&structpb.Struct{})); err != nil {
		t.Fatalf("fresh assertion: %v", err)
	}
	mu.Lock()
	current = now.Add(31 * time.Second)
	mu.Unlock()
	_, err := client.CallUnary(context.Background(), connect.NewRequest(&structpb.Struct{}))
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("assertion past exp by the server clock: %v", err)
	}
	assertRejectionLogged(t, logs.Since(0), unaryProcedure, "expired")
}

func TestFromContextWithoutMiddleware(t *testing.T) {
	if c, ok := internalauth.FromContext(context.Background()); ok || c != (internalauth.Caller{}) {
		t.Errorf("FromContext = %+v, %v", c, ok)
	}
}

func TestClientInterceptorLeavesHandlersAlone(t *testing.T) {
	var called bool
	next := connect.StreamingHandlerFunc(func(context.Context, connect.StreamingHandlerConn) error {
		called = true
		return nil
	})
	wrapped := internalauth.ClientInterceptor(key, "gateway", "example", fixedNow).WrapStreamingHandler(next)
	if err := wrapped(context.Background(), nil); err != nil || !called {
		t.Errorf("WrapStreamingHandler did not pass through: %v %v", err, called)
	}
}

func assertUnauthenticatedBody(t *testing.T, body []byte) {
	t.Helper()
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details []struct {
			Type string `json:"type"`
		} `json:"details"`
	}
	if err := json.Unmarshal(body, &e); err != nil || e.Code != "unauthenticated" || e.Message != internalauth.CodeRejected {
		t.Errorf("body = %s, want Connect unauthenticated %q", body, internalauth.CodeRejected)
	}
}

func TestMiddlewareRejectsOpenPrefixBypasses(t *testing.T) {
	srv, s, logs := server(t, fixedNow)
	client := *srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	tests := map[string]struct {
		rawPath   string
		procedure string
	}{
		"uppercase percent2F system": {"/acme.system.v1.SystemService%2Ffoo", "other"},
		"lowercase percent2f system": {"/acme.system.v1.SystemService%2ffoo", "other"},
		"uppercase percent2F health": {"/grpc.health.v1.Health%2Ffoo", "other"},
		"lowercase percent2f health": {"/grpc.health.v1.Health%2ffoo", "other"},
		"dotdot traversal system":    {"/acme.system.v1.SystemService/../acme.example.v1.ExampleService/Ping", "other"},
		"dotdot traversal health":    {"/grpc.health.v1.Health/../anything", "other"},
		"unregistered system method": {"/acme.system.v1.SystemService/Other", "/acme.system.v1.SystemService/Other"},
		"unregistered health method": {"/grpc.health.v1.Health/Other", "/grpc.health.v1.Health/Other"},
		"extra segment under info":   {"/acme.system.v1.SystemService/GetInfo/extra", "other"},
		"extra segment under check":  {"/grpc.health.v1.Health/Check/extra", "other"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mark := logs.Len()
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+tt.rawPath, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("GET %s: %v", tt.rawPath, err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("GET %s = %d %s, want 401", tt.rawPath, resp.StatusCode, body)
			}
			assertUnauthenticatedBody(t, body)
			assertRejectionLogged(t, logs.Since(mark), tt.procedure, "missing")
		})
	}
	if _, _, n := s.last(); n != 0 {
		t.Errorf("bypass requests reached the handler %d times", n)
	}
}

func TestMiddlewareAllowsExactOpenPaths(t *testing.T) {
	openPaths := []string{
		"/healthz",
		"/readyz",
		"/grpc.health.v1.Health/Check",
		"/grpc.health.v1.Health/Watch",
		"/grpc.health.v1.Health/List",
		"/acme.system.v1.SystemService/GetInfo",
	}
	for _, p := range openPaths {
		t.Run(p, func(t *testing.T) {
			logs := &syncBuffer{}
			var reached bool
			h := internalauth.Middleware(key, "example", fixedNow, jsonLogger(logs), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			}))
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "http://example.test"+p, nil)
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !reached {
				t.Errorf("path %s: status=%d reached=%v, want 200 and reached", p, rec.Code, reached)
			}
			if out := logs.Since(0); out != "" {
				t.Errorf("open path %s logged: %s", p, out)
			}
		})
	}
}

func TestMiddlewareRejectsDuplicateAssertionHeaders(t *testing.T) {
	valid1 := internalauth.Issue(key, "gateway", "example", "1", now)
	valid2 := internalauth.Issue(key, "gateway", "example", "2", now)
	tests := map[string][]string{
		"two valid headers":   {valid1, valid2},
		"valid and empty":     {valid1, ""},
		"duplicate identical": {valid1, valid1},
	}
	for name, values := range tests {
		t.Run(name, func(t *testing.T) {
			r := unsignedRequest(unaryProcedure, "")
			for _, v := range values {
				r.Header.Add(internalauth.Header, v)
			}
			rec, out := reject(t, r)
			assertUnauthenticatedBody(t, rec.Body.Bytes())
			assertRejectionLogged(t, out, unaryProcedure, "malformed")
		})
	}
}

func TestVerifyRejectsEmptyKey(t *testing.T) {
	valid := internalauth.Issue(key, "gateway", "example", "42", now)
	forgedNil := forge(nil, `{"iss":"gateway","aud":"example","exp":`+unix(now.Add(10*time.Second))+`}`)
	forgedEmpty := forge([]byte{}, `{"iss":"gateway","aud":"example","exp":`+unix(now.Add(10*time.Second))+`}`)
	tests := map[string]struct {
		key       []byte
		assertion string
	}{
		"nil key with valid assertion":          {nil, valid},
		"empty key with valid assertion":        {[]byte{}, valid},
		"nil key with nil-forged assertion":     {nil, forgedNil},
		"empty key with empty-forged assertion": {[]byte{}, forgedEmpty},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c, err := internalauth.Verify(tt.key, tt.assertion, "example", now)
			if !errors.Is(err, internalauth.ErrInvalid) {
				t.Errorf("Verify = %+v, %v; want ErrInvalid", c, err)
			}
			if c != (internalauth.Caller{}) {
				t.Errorf("caller = %+v, want zero", c)
			}
			if got := internalauth.Reason(err); got != "bad_signature" {
				t.Errorf("Reason = %q, want bad_signature", got)
			}
		})
	}
}

func TestVerifyRejectsEmptyIssuerAndAudience(t *testing.T) {
	exp := unix(now.Add(10 * time.Second))
	tests := map[string]struct {
		payload  string
		audience string
		reason   string
	}{
		"empty iss":      {`{"iss":"","aud":"example","exp":` + exp + `}`, "example", "malformed"},
		"missing iss":    {`{"aud":"example","exp":` + exp + `}`, "example", "malformed"},
		"empty audience": {`{"iss":"gateway","aud":"","exp":` + exp + `}`, "", "wrong_audience"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c, err := internalauth.Verify(key, forge(key, tt.payload), tt.audience, now)
			if !errors.Is(err, internalauth.ErrInvalid) {
				t.Errorf("Verify = %+v, %v; want ErrInvalid", c, err)
			}
			if c != (internalauth.Caller{}) {
				t.Errorf("caller = %+v, want zero", c)
			}
			if got := internalauth.Reason(err); got != tt.reason {
				t.Errorf("Reason = %q, want %q", got, tt.reason)
			}
		})
	}
}

func TestClientInterceptorSkipsServerRequests(t *testing.T) {
	tests := map[string]string{
		"no incoming header":        "",
		"preserves existing header": "incoming-assertion",
	}
	for name, incoming := range tests {
		t.Run(name, func(t *testing.T) {
			var sawHeader string
			var sawIsClient bool
			mux := http.NewServeMux()
			mux.Handle(unaryProcedure, connect.NewUnaryHandler(
				unaryProcedure,
				func(_ context.Context, req *connect.Request[structpb.Struct]) (*connect.Response[structpb.Struct], error) {
					sawIsClient = req.Spec().IsClient
					sawHeader = req.Header().Get(internalauth.Header)
					return connect.NewResponse(&structpb.Struct{}), nil
				},
				connect.WithInterceptors(internalauth.ClientInterceptor(key, "gateway", "example", fixedNow)),
			))
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			req := connect.NewRequest(&structpb.Struct{})
			if incoming != "" {
				req.Header().Set(internalauth.Header, incoming)
			}
			client := connect.NewClient[structpb.Struct, structpb.Struct](srv.Client(), srv.URL+unaryProcedure)
			if _, err := client.CallUnary(context.Background(), req); err != nil {
				t.Fatalf("CallUnary: %v", err)
			}
			if sawIsClient {
				t.Error("expected server-side handler to see IsClient=false")
			}
			if sawHeader != incoming {
				t.Errorf("handler saw %s = %q, want %q", internalauth.Header, sawHeader, incoming)
			}
		})
	}
}
