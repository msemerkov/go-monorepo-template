package internalauth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpchealth"

	commonv1 "example.com/acme/gen/go/acme/common/v1"
	"example.com/acme/gen/go/acme/system/v1/systemv1connect"
)

const (
	Header = "Acme-Assertion"
	TTL    = 30 * time.Second

	CodeRejected = "internal_auth_rejected"

	// maxAhead is TTL plus 5 s of clock skew between services.
	maxAhead = 35 * time.Second
	version  = "v1"

	maxProcedureBytes = 200
	otherProcedure    = "other"
)

var ErrInvalid = errors.New("internalauth: invalid assertion")

var (
	errMissing       = invalidError{reason: "missing"}
	errMalformed     = invalidError{reason: "malformed"}
	errBadSignature  = invalidError{reason: "bad_signature"}
	errExpired       = invalidError{reason: "expired"}
	errTooFarAhead   = invalidError{reason: "too_far_ahead"}
	errWrongAudience = invalidError{reason: "wrong_audience"}
)

type invalidError struct {
	reason string
}

func (e invalidError) Error() string {
	return ErrInvalid.Error() + ": " + e.reason
}

func (e invalidError) Unwrap() error {
	return ErrInvalid
}

// Reason returns why Verify rejected an assertion, or "" if err did not come
// from Verify.
func Reason(err error) string {
	var e invalidError
	if errors.As(err, &e) {
		return e.reason
	}
	return ""
}

var encoding = base64.RawURLEncoding

var procedurePattern = regexp.MustCompile(`^/[A-Za-z0-9_.]+/[A-Za-z0-9_]+$`)

// Caller is the verified issuer and subject of an assertion. Subject is empty
// for anonymous calls.
type Caller struct {
	Issuer  string
	Subject string
}

type payload struct {
	Iss string `json:"iss"`
	Aud string `json:"aud"`
	Exp int64  `json:"exp"`
	Sub string `json:"sub,omitempty"`
}

func Issue(key []byte, issuer, audience, subject string, now time.Time) string {
	body, _ := json.Marshal(payload{Iss: issuer, Aud: audience, Exp: now.Add(TTL).Unix(), Sub: subject})
	signed := version + "." + encoding.EncodeToString(body)
	return signed + "." + encoding.EncodeToString(sign(key, signed))
}

// Verify reports every rejection as ErrInvalid; Reason tells which check
// failed. The payload is parsed only after the signature matches.
func Verify(key []byte, assertion, audience string, now time.Time) (Caller, error) {
	if assertion == "" {
		return Caller{}, errMissing
	}
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 || parts[0] != version {
		return Caller{}, errMalformed
	}
	sig, err := encoding.DecodeString(parts[2])
	if err != nil {
		return Caller{}, errMalformed
	}
	// Verify rejects empty keys before hmac.Equal so an empty key never validates
	// a forged empty-key HMAC.
	if len(key) == 0 || !hmac.Equal(sig, sign(key, parts[0]+"."+parts[1])) {
		return Caller{}, errBadSignature
	}
	body, err := encoding.DecodeString(parts[1])
	if err != nil {
		return Caller{}, errMalformed
	}
	var p payload
	if err := json.Unmarshal(body, &p); err != nil || p.Iss == "" {
		return Caller{}, errMalformed
	}
	// Whole unix seconds: time.Unix overflows for exp near MaxInt64.
	if p.Exp <= now.Unix() {
		return Caller{}, errExpired
	}
	if p.Exp > now.Add(maxAhead).Unix() {
		return Caller{}, errTooFarAhead
	}
	if audience == "" || p.Aud != audience {
		return Caller{}, errWrongAudience
	}
	return Caller{Issuer: p.Iss, Subject: p.Sub}, nil
}

func sign(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

type callerKey struct{}

// FromContext returns the caller verified by Middleware.
func FromContext(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	return c, ok
}

// Middleware admits a request to next only with a valid assertion addressed to
// audience; health, readiness and SystemService stay open. A rejected request
// gets a Connect unauthenticated error with ErrorDetail CodeRejected and is
// logged at warn level; the reason stays in the log, not in the answer.
func Middleware(key []byte, audience string, now func() time.Time, logger *slog.Logger, next http.Handler) http.Handler {
	errorWriter := connect.NewErrorWriter()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		if open(path) {
			next.ServeHTTP(w, r)
			return
		}
		caller, err := verifyHeader(key, r.Header.Values(Header), audience, now())
		if err != nil {
			logger.WarnContext(r.Context(), "internal call rejected",
				slog.String("procedure", procedure(path)),
				slog.String("reason", Reason(err)),
			)
			_ = errorWriter.Write(w, r, rejected())
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, caller)))
	})
}

func verifyHeader(key []byte, vals []string, audience string, now time.Time) (Caller, error) {
	if len(vals) > 1 {
		return Caller{}, errMalformed
	}
	var assertion string
	if len(vals) == 1 {
		assertion = vals[0]
	}
	return Verify(key, assertion, audience, now)
}

func rejected() error {
	err := connect.NewError(connect.CodeUnauthenticated, errors.New(CodeRejected))
	if d, derr := connect.NewErrorDetail(&commonv1.ErrorDetail{Code: CodeRejected}); derr == nil {
		err.AddDetail(d)
	}
	return err
}

// procedure keeps the path only in the form of a Connect procedure: the caller
// chooses the path, so anything else would put arbitrary text in the log.
func procedure(path string) string {
	if len(path) > maxProcedureBytes || !procedurePattern.MatchString(path) {
		return otherProcedure
	}
	return path
}

func open(path string) bool {
	switch path {
	case "/healthz", "/readyz",
		"/" + grpchealth.HealthV1ServiceName + "/Check",
		"/" + grpchealth.HealthV1ServiceName + "/Watch",
		"/" + grpchealth.HealthV1ServiceName + "/List",
		systemv1connect.SystemServiceGetInfoProcedure:
		return true
	default:
		return false
	}
}

type subjectKey struct{}

// WithSubject makes calls issued with ctx through a client with
// ClientInterceptor act on behalf of subject.
func WithSubject(ctx context.Context, subject string) context.Context {
	return context.WithValue(ctx, subjectKey{}, subject)
}

// ClientInterceptor signs every outgoing call, unary and streaming, with an
// assertion from issuer to audience.
func ClientInterceptor(key []byte, issuer, audience string, now func() time.Time) connect.Interceptor {
	return clientInterceptor{key: key, issuer: issuer, audience: audience, now: now}
}

type clientInterceptor struct {
	key      []byte
	issuer   string
	audience string
	now      func() time.Time
}

func (c clientInterceptor) assertion(ctx context.Context) string {
	subject, _ := ctx.Value(subjectKey{}).(string)
	return Issue(c.key, c.issuer, c.audience, subject, c.now())
}

func (c clientInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if !req.Spec().IsClient {
			return next(ctx, req)
		}
		req.Header().Set(Header, c.assertion(ctx))
		return next(ctx, req)
	}
}

func (c clientInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := next(ctx, spec)
		conn.RequestHeader().Set(Header, c.assertion(ctx))
		return conn
	}
}

func (c clientInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}
