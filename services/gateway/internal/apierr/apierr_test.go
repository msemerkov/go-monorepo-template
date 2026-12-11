package apierr_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"

	commonv1 "example.com/acme/gen/go/acme/common/v1"
	"example.com/acme/services/gateway/internal/apierr"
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

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func write(t *testing.T, err error) (*httptest.ResponseRecorder, string) {
	t.Helper()
	return writeReq(t, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/example", nil), err)
}

func writeReq(t *testing.T, req *http.Request, err error) (*httptest.ResponseRecorder, string) {
	t.Helper()
	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	rec := httptest.NewRecorder()
	apierr.Write(rec, req, logger, err)
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	return rec, logs.String()
}

func withDetail(t *testing.T, code connect.Code, msg string, d *commonv1.ErrorDetail) *connect.Error {
	t.Helper()
	err := connect.NewError(code, errors.New(msg))
	detail, derr := connect.NewErrorDetail(d)
	if derr != nil {
		t.Fatal(derr)
	}
	err.AddDetail(detail)
	return err
}

func structOf(t *testing.T, m map[string]any) *structpb.Struct {
	t.Helper()
	s, err := structpb.NewStruct(m)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTableWithoutDetail(t *testing.T) {
	tests := []struct {
		code   connect.Code
		status int
		error  string
	}{
		{connect.CodeInvalidArgument, http.StatusUnprocessableEntity, "invalid_request"},
		{connect.CodeFailedPrecondition, http.StatusBadRequest, "bad_request"},
		{connect.CodeUnauthenticated, http.StatusUnauthorized, "not_authenticated"},
		{connect.CodePermissionDenied, http.StatusForbidden, "forbidden"},
		{connect.CodeNotFound, http.StatusNotFound, "not_found"},
		{connect.CodeAlreadyExists, http.StatusConflict, "conflict"},
		{connect.CodeResourceExhausted, http.StatusTooManyRequests, "too_many_requests"},
		{connect.CodeUnavailable, http.StatusServiceUnavailable, "service_unavailable"},
		{connect.CodeDeadlineExceeded, http.StatusServiceUnavailable, "service_unavailable"},
		{connect.CodeInternal, http.StatusInternalServerError, "internal_error"},
		{connect.CodeUnknown, http.StatusInternalServerError, "internal_error"},
		{connect.CodeCanceled, http.StatusInternalServerError, "internal_error"},
		{connect.CodeAborted, http.StatusInternalServerError, "internal_error"},
		{connect.CodeOutOfRange, http.StatusInternalServerError, "internal_error"},
		{connect.CodeUnimplemented, http.StatusInternalServerError, "internal_error"},
		{connect.CodeDataLoss, http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.code.String(), func(t *testing.T) {
			rec, _ := write(t, connect.NewError(tt.code, errors.New("upstream text")))
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			want := fmt.Sprintf(`{"detail":{"error":%q}}`, tt.error)
			if got := strings.TrimSpace(rec.Body.String()); got != want {
				t.Errorf("body = %s, want %s", got, want)
			}
		})
	}
}

func TestPlainErrorIsInternal(t *testing.T) {
	rec, logs := write(t, errors.New("dial tcp 10.0.0.5:8081: connection refused"))
	if rec.Code != http.StatusInternalServerError || strings.TrimSpace(rec.Body.String()) != `{"detail":{"error":"internal_error"}}` {
		t.Errorf("response = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logs, `"level":"ERROR"`) {
		t.Errorf("not logged at error level: %s", logs)
	}
}

func TestDetailCodeAndContext(t *testing.T) {
	err := withDetail(t, connect.CodeInvalidArgument, "weak_password", &commonv1.ErrorDetail{
		Code:    "weak_password",
		Context: structOf(t, map[string]any{"issues": []any{"password_too_short", "password_equals_login"}}),
	})
	rec, logs := write(t, err)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want 422", rec.Code)
	}
	want := `{"detail":{"error":"weak_password","issues":["password_too_short","password_equals_login"]}}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
	if logs != "" {
		t.Errorf("a 4xx answer was logged: %s", logs)
	}
}

func TestDetailCodes(t *testing.T) {
	tests := []struct {
		code   connect.Code
		detail string
		status int
	}{
		{connect.CodeUnauthenticated, "bad_credentials", http.StatusUnauthorized},
		{connect.CodePermissionDenied, "account_blocked", http.StatusForbidden},
		{connect.CodeAlreadyExists, "email_taken", http.StatusConflict},
		{connect.CodeAlreadyExists, "login_taken", http.StatusConflict},
		{connect.CodeInvalidArgument, "invalid_email", http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		t.Run(tt.detail, func(t *testing.T) {
			rec, _ := write(t, withDetail(t, tt.code, "text", &commonv1.ErrorDetail{Code: tt.detail}))
			want := fmt.Sprintf(`{"detail":{"error":%q}}`, tt.detail)
			if rec.Code != tt.status || strings.TrimSpace(rec.Body.String()) != want {
				t.Errorf("response = %d %s, want %d %s", rec.Code, rec.Body.String(), tt.status, want)
			}
		})
	}
}

func TestContextCannotOverrideError(t *testing.T) {
	err := withDetail(t, connect.CodeAlreadyExists, "x", &commonv1.ErrorDetail{
		Code:    "email_taken",
		Context: structOf(t, map[string]any{"error": "forged", "field": "email"}),
	})
	rec, _ := write(t, err)
	var body struct {
		Detail map[string]any `json:"detail"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Detail["error"] != "email_taken" || body.Detail["field"] != "email" || len(body.Detail) != 2 {
		t.Errorf("detail = %v", body.Detail)
	}
}

func TestEmptyDetailFallsBackToTable(t *testing.T) {
	for name, d := range map[string]*commonv1.ErrorDetail{
		"empty code":    {},
		"empty context": {Code: "login_taken", Context: &structpb.Struct{}},
	} {
		t.Run(name, func(t *testing.T) {
			rec, _ := write(t, withDetail(t, connect.CodeAlreadyExists, "x", d))
			want := `{"detail":{"error":"conflict"}}`
			if d.GetCode() != "" {
				want = `{"detail":{"error":"login_taken"}}`
			}
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusConflict || got != want {
				t.Errorf("response = %d %s, want 409 %s", rec.Code, got, want)
			}
		})
	}
	// A detail of another message type is not an ErrorDetail.
	err := connect.NewError(connect.CodeAlreadyExists, errors.New("x"))
	other, derr := connect.NewErrorDetail(structOf(t, map[string]any{"code": "email_taken"}))
	if derr != nil {
		t.Fatal(derr)
	}
	err.AddDetail(other)
	if rec, _ := write(t, err); strings.TrimSpace(rec.Body.String()) != `{"detail":{"error":"conflict"}}` {
		t.Errorf("foreign detail used: %s", rec.Body.String())
	}
}

// 5xx answers always carry the table code and are logged; the service's text
// and detail stay out of the response.
func TestServerErrorsUseTableCodeAndLog(t *testing.T) {
	for _, code := range []connect.Code{connect.CodeInternal, connect.CodeUnavailable, connect.CodeDeadlineExceeded} {
		t.Run(code.String(), func(t *testing.T) {
			err := withDetail(t, code, "pq: secret-internal-text at db.internal:5432", &commonv1.ErrorDetail{
				Code:    "leaky_code",
				Context: structOf(t, map[string]any{"hint": "secret-context"}),
			})
			rec, logs := write(t, err)
			want := `{"detail":{"error":"internal_error"}}`
			if code != connect.CodeInternal {
				want = `{"detail":{"error":"service_unavailable"}}`
			}
			if got := strings.TrimSpace(rec.Body.String()); got != want {
				t.Errorf("body = %s, want %s", got, want)
			}
			var record map[string]any
			if jerr := json.Unmarshal([]byte(strings.TrimSpace(logs)), &record); jerr != nil {
				t.Fatalf("want exactly one JSON log record, got %q", logs)
			}
			if record["level"] != "ERROR" || record["code"] != code.String() {
				t.Errorf("log record = %v", record)
			}
			if record["detail_code"] != "leaky_code" {
				t.Errorf("detail_code = %v, want leaky_code", record["detail_code"])
			}
		})
	}
}

func oneRecord(t *testing.T, logs string) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(logs), "\n")
	if len(lines) != 1 {
		t.Fatalf("want exactly one log record, got %q", logs)
	}
	var record map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &record); err != nil {
		t.Fatalf("log record %q is not JSON: %v", lines[0], err)
	}
	return record
}

// A rejected internal assertion is the gateway's own failure: the override
// table wins over every Connect code, the client gets 500 internal_error and
// the error record names the detail code.
func TestInternalAuthRejectedIsInternalError(t *testing.T) {
	for _, code := range []connect.Code{
		connect.CodeUnauthenticated, connect.CodeInvalidArgument, connect.CodePermissionDenied,
		connect.CodeAlreadyExists, connect.CodeUnavailable, connect.CodeDeadlineExceeded,
		connect.CodeInternal, connect.CodeUnknown,
	} {
		t.Run(code.String(), func(t *testing.T) {
			err := withDetail(t, code, "internal_auth_rejected", &commonv1.ErrorDetail{
				Code:    "internal_auth_rejected",
				Context: structOf(t, map[string]any{"hint": "context-marker"}),
			})
			rec, logs := write(t, err)
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusInternalServerError || got != `{"detail":{"error":"internal_error"}}` {
				t.Errorf("response = %d %s, want 500 internal_error", rec.Code, got)
			}
			record := oneRecord(t, logs)
			if record["level"] != "ERROR" || record["msg"] != "service call failed" || record["code"] != code.String() ||
				record["detail_code"] != "internal_auth_rejected" {
				t.Errorf("log record = %v", record)
			}
			if s, _ := record["error"].(string); s == "" {
				t.Errorf("log record has no error text: %v", record)
			}
		})
	}
}

// Unauthenticated answers from upstream services and bare unauthenticated
// errors stay 401 and are not logged.
func TestUnauthenticatedStays401(t *testing.T) {
	tests := map[string]struct {
		err  error
		code string
	}{
		"not_authenticated": {withDetail(t, connect.CodeUnauthenticated, "not_authenticated", &commonv1.ErrorDetail{Code: "not_authenticated"}), "not_authenticated"},
		"bad_credentials":   {withDetail(t, connect.CodeUnauthenticated, "bad_credentials", &commonv1.ErrorDetail{Code: "bad_credentials"}), "bad_credentials"},
		"bare":              {connect.NewError(connect.CodeUnauthenticated, nil), "not_authenticated"},
		"empty detail code": {withDetail(t, connect.CodeUnauthenticated, "x", &commonv1.ErrorDetail{}), "not_authenticated"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			rec, logs := write(t, tt.err)
			want := fmt.Sprintf(`{"detail":{"error":%q}}`, tt.code)
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusUnauthorized || got != want {
				t.Errorf("response = %d %s, want 401 %s", rec.Code, got, want)
			}
			if logs != "" {
				t.Errorf("a 401 answer was logged: %s", logs)
			}
		})
	}
}

// detail_code appears only when the error carries an ErrorDetail, and an
// empty detail code applies no override.
func TestServerErrorRecordWithoutDetailCode(t *testing.T) {
	foreign := connect.NewError(connect.CodeInternal, errors.New("x"))
	other, derr := connect.NewErrorDetail(structOf(t, map[string]any{"code": "internal_auth_rejected"}))
	if derr != nil {
		t.Fatal(derr)
	}
	foreign.AddDetail(other)
	tests := map[string]struct {
		err    error
		status int
		code   string
	}{
		"no detail":         {connect.NewError(connect.CodeInternal, errors.New("x")), http.StatusInternalServerError, "internal_error"},
		"plain error":       {errors.New("x"), http.StatusInternalServerError, "internal_error"},
		"foreign detail":    {foreign, http.StatusInternalServerError, "internal_error"},
		"empty detail code": {withDetail(t, connect.CodeUnavailable, "x", &commonv1.ErrorDetail{}), http.StatusServiceUnavailable, "service_unavailable"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			rec, logs := write(t, tt.err)
			want := fmt.Sprintf(`{"detail":{"error":%q}}`, tt.code)
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != tt.status || got != want {
				t.Errorf("response = %d %s, want %d %s", rec.Code, got, tt.status, want)
			}
			record := oneRecord(t, logs)
			if record["level"] != "ERROR" || record["msg"] != "service call failed" {
				t.Errorf("log record = %v", record)
			}
			if v, ok := record["detail_code"]; ok {
				t.Errorf("detail_code = %v, want no such attribute", v)
			}
		})
	}
}

func TestDetailCode(t *testing.T) {
	foreign := connect.NewError(connect.CodeUnauthenticated, errors.New("internal_auth_rejected"))
	other, derr := connect.NewErrorDetail(structOf(t, map[string]any{"code": "internal_auth_rejected"}))
	if derr != nil {
		t.Fatal(derr)
	}
	foreign.AddDetail(other)
	tests := map[string]struct {
		err  error
		want string
	}{
		"nil":               {nil, ""},
		"plain error":       {errors.New("internal_auth_rejected"), ""},
		"no detail":         {connect.NewError(connect.CodeUnauthenticated, errors.New("internal_auth_rejected")), ""},
		"foreign detail":    {foreign, ""},
		"empty detail code": {withDetail(t, connect.CodeUnauthenticated, "x", &commonv1.ErrorDetail{}), ""},
		"rejected":          {withDetail(t, connect.CodeUnauthenticated, "x", &commonv1.ErrorDetail{Code: "internal_auth_rejected"}), "internal_auth_rejected"},
		"bad_credentials": {
			withDetail(t, connect.CodeUnauthenticated, "x", &commonv1.ErrorDetail{
				Code: "bad_credentials", Context: structOf(t, map[string]any{"k": "v"}),
			}),
			"bad_credentials",
		},
	}
	for name, tt := range tests {
		if got := apierr.DetailCode(tt.err); got != tt.want {
			t.Errorf("%s: DetailCode = %q, want %q", name, got, tt.want)
		}
	}
}

func TestClientCanceledLogsAtDebug(t *testing.T) {
	t.Run("client canceled CodeCanceled logs DEBUG", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/example?token=secret", nil)
		rec, logs := writeReq(t, req, connect.NewError(connect.CodeCanceled, context.Canceled))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusInternalServerError || got != `{"detail":{"error":"internal_error"}}` {
			t.Errorf("response = %d %s, want 500 internal_error", rec.Code, got)
		}
		record := oneRecord(t, logs)
		if record["level"] != "DEBUG" {
			t.Errorf("level = %v, want DEBUG (record=%v)", record["level"], record)
		}
		if record["method"] != http.MethodPost || record["path"] != "/api/example" || record["code"] != connect.CodeCanceled.String() {
			t.Errorf("log record = %v", record)
		}
		if s, _ := record["error"].(string); s == "" {
			t.Errorf("log record missing error attribute: %v", record)
		}
		if strings.Contains(logs, "token=secret") {
			t.Errorf("log leaked query string: %s", logs)
		}
	})

	t.Run("server CodeCanceled with active ctx still logs ERROR", func(t *testing.T) {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/example", nil)
		rec, logs := writeReq(t, req, connect.NewError(connect.CodeCanceled, errors.New("upstream aborted")))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusInternalServerError || got != `{"detail":{"error":"internal_error"}}` {
			t.Errorf("response = %d %s, want 500 internal_error", rec.Code, got)
		}
		record := oneRecord(t, logs)
		if record["level"] != "ERROR" {
			t.Errorf("level = %v, want ERROR", record["level"])
		}
		if record["method"] != http.MethodPost || record["path"] != "/api/example" || record["code"] != connect.CodeCanceled.String() {
			t.Errorf("log record = %v", record)
		}
	})

	t.Run("internal_auth_rejected override still logs ERROR when ctx canceled", func(t *testing.T) {
		for _, code := range []connect.Code{connect.CodeCanceled, connect.CodeUnauthenticated} {
			t.Run(code.String(), func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/example?secret=1", nil)
				err := withDetail(t, code, "internal_auth_rejected", &commonv1.ErrorDetail{Code: "internal_auth_rejected"})
				rec, logs := writeReq(t, req, err)
				if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusInternalServerError || got != `{"detail":{"error":"internal_error"}}` {
					t.Errorf("response = %d %s, want 500 internal_error", rec.Code, got)
				}
				record := oneRecord(t, logs)
				if record["level"] != "ERROR" || record["detail_code"] != "internal_auth_rejected" {
					t.Errorf("log record = %v, want ERROR with detail_code", record)
				}
				if record["method"] != http.MethodPost || record["path"] != "/api/example" {
					t.Errorf("log record missing method/path = %v", record)
				}
			})
		}
	})
}

func TestServerErrorLogIncludesMethodAndPath(t *testing.T) {
	tests := map[string]error{
		"internal":    connect.NewError(connect.CodeInternal, errors.New("boom")),
		"unavailable": connect.NewError(connect.CodeUnavailable, errors.New("down")),
		"plain":       errors.New("dial tcp 10.0.0.5:8081: refused"),
		"auth override": withDetail(t, connect.CodeUnauthenticated, "internal_auth_rejected", &commonv1.ErrorDetail{
			Code: "internal_auth_rejected",
		}),
	}
	for name, err := range tests {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/example?secret=1", nil)
			_, logs := writeReq(t, req, err)
			record := oneRecord(t, logs)
			if record["level"] != "ERROR" {
				t.Errorf("level = %v, want ERROR", record["level"])
			}
			if record["method"] != http.MethodPost || record["path"] != "/api/example" {
				t.Errorf("method/path = (%v, %v), want (POST, /api/example)", record["method"], record["path"])
			}
			if strings.Contains(logs, "secret=1") {
				t.Errorf("log leaked query string: %s", logs)
			}
		})
	}
}
