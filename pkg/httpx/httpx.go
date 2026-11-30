package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
)

const (
	CodeNotFound         = "not_found"
	CodeMethodNotAllowed = "method_not_allowed"
	CodeNotReady         = "not_ready"
	CodeInternalError    = "internal_error"
)

type errorBody struct {
	Detail errorDetail `json:"detail"`
}

type errorDetail struct {
	Error string `json:"error"`
}

func JSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		body, _ = json.Marshal(errorBody{Detail: errorDetail{Error: CodeInternalError}})
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func Error(w http.ResponseWriter, status int, code string) {
	JSON(w, status, errorBody{Detail: errorDetail{Error: code}})
}

func OK(w http.ResponseWriter) {
	JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func NotFound(w http.ResponseWriter, _ *http.Request) {
	Error(w, http.StatusNotFound, CodeNotFound)
}

// Method serves only the given method (GET also admits HEAD) and answers any
// other method with a JSON 405.
func Method(method string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method && (method != http.MethodGet || r.Method != http.MethodHead) {
			allow := method
			if method == http.MethodGet {
				allow = http.MethodGet + ", " + http.MethodHead
			}
			w.Header().Set("Allow", allow)
			Error(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed)
			return
		}
		h(w, r)
	}
}

// Recover turns a panic in next into a JSON 500 and an error-level log record.
// http.ErrAbortHandler is re-panicked to keep net/http semantics.
func Recover(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(rec)
			}
			logger.ErrorContext(r.Context(), "http handler panic",
				slog.String("panic", fmt.Sprint(rec)),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.String("stack", string(debug.Stack())),
			)
			Error(w, http.StatusInternalServerError, CodeInternalError)
		}()
		next.ServeHTTP(w, r)
	})
}
