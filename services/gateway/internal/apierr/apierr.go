package apierr

import (
	"errors"
	"log/slog"
	"net/http"

	"connectrpc.com/connect"

	commonv1 "example.com/acme/gen/go/acme/common/v1"
	"example.com/acme/pkg/httpx"
	"example.com/acme/pkg/internalauth"
)

type mapping struct {
	status int
	code   string
}

var byCode = map[connect.Code]mapping{
	connect.CodeInvalidArgument:    {http.StatusUnprocessableEntity, "invalid_request"},
	connect.CodeFailedPrecondition: {http.StatusBadRequest, "bad_request"},
	connect.CodeUnauthenticated:    {http.StatusUnauthorized, "not_authenticated"},
	connect.CodePermissionDenied:   {http.StatusForbidden, "forbidden"},
	connect.CodeNotFound:           {http.StatusNotFound, httpx.CodeNotFound},
	connect.CodeAlreadyExists:      {http.StatusConflict, "conflict"},
	connect.CodeResourceExhausted:  {http.StatusTooManyRequests, "too_many_requests"},
	connect.CodeUnavailable:        {http.StatusServiceUnavailable, "service_unavailable"},
	connect.CodeDeadlineExceeded:   {http.StatusServiceUnavailable, "service_unavailable"},
}

var internalError = mapping{http.StatusInternalServerError, httpx.CodeInternalError}

// overrides maps an ErrorDetail code to the status its endpoint or
// inter-service mechanism requires instead of the Connect code's.
var overrides = map[string]int{
	internalauth.CodeRejected: http.StatusInternalServerError,
}

// Write answers with the error of a service call. The status comes from
// overrides by ErrorDetail.code, else from the Connect code; detail.error is
// ErrorDetail.code or the code's default, and the ErrorDetail context adds
// sibling keys. A 5xx answer always carries its status's default code and is
// logged, so no service error text reaches the client.
func Write(w http.ResponseWriter, r *http.Request, logger *slog.Logger, err error) {
	code := connect.CodeOf(err)
	d := errorDetail(err)
	detailCode := d.GetCode()
	m, ok := byCode[code]
	if !ok {
		m = internalError
	}
	status, overridden := overrides[detailCode]
	if overridden {
		m = mapping{status, detailCode}
	}
	if m.status >= http.StatusInternalServerError {
		logServerError(r, logger, code, detailCode, overridden, err)
		httpx.Error(w, m.status, serverErrorCode(m.status))
		return
	}
	detail := map[string]any{}
	if d != nil {
		for k, v := range d.GetContext().AsMap() {
			detail[k] = v
		}
		if detailCode != "" {
			m.code = detailCode
		}
	}
	detail["error"] = m.code
	httpx.JSON(w, m.status, map[string]any{"detail": detail})
}

func logServerError(r *http.Request, logger *slog.Logger, code connect.Code, detailCode string, overridden bool, err error) {
	attrs := []any{
		slog.String("method", r.Method),
		slog.String("path", r.URL.Path),
		slog.String("code", code.String()),
		slog.Any("error", err),
	}
	if detailCode != "" {
		attrs = append(attrs, slog.String("detail_code", detailCode))
	}
	if !overridden && code == connect.CodeCanceled && r.Context().Err() != nil {
		logger.DebugContext(r.Context(), "service call canceled by client", attrs...)
		return
	}
	logger.ErrorContext(r.Context(), "service call failed", attrs...)
}

func serverErrorCode(status int) string {
	if status == http.StatusServiceUnavailable {
		return byCode[connect.CodeUnavailable].code
	}
	return internalError.code
}

// DetailCode returns ErrorDetail.code of a service call error, or "" if the
// error carries no ErrorDetail.
func DetailCode(err error) string {
	return errorDetail(err).GetCode()
}

func errorDetail(err error) *commonv1.ErrorDetail {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return nil
	}
	for _, d := range ce.Details() {
		if v, err := d.Value(); err == nil {
			if detail, ok := v.(*commonv1.ErrorDetail); ok {
				return detail
			}
		}
	}
	return nil
}
