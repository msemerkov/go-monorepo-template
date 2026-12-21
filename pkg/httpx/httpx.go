package httpx

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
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

type responseState struct {
	http.ResponseWriter
	started bool
}

func (w *responseState) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseState) WriteHeader(code int) {
	w.ResponseWriter.WriteHeader(code)
	// Informational responses except 101 still allow a final status.
	if code >= 200 || code == http.StatusSwitchingProtocols {
		w.started = true
	}
}

func (w *responseState) Write(body []byte) (int, error) {
	w.started = true
	return w.ResponseWriter.Write(body)
}

// ResponseController prefers FlushError to Flush and can traverse other wrappers.
func (w *responseState) FlushError() error {
	err := http.NewResponseController(w.ResponseWriter).Flush()
	if !errors.Is(err, http.ErrNotSupported) {
		w.started = true
	}
	return err
}

type streamWriter struct{ *responseState }

func (w streamWriter) Flush() { _ = w.FlushError() }

type hijacker struct {
	state *responseState
}

func (h hijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(h.state.ResponseWriter).Hijack()
	if err == nil {
		h.state.started = true
	}
	return conn, rw, err
}

// Connect checks Flusher directly. Keep the optional interfaces of the
// underlying writer without advertising HTTP/1 hijacking on HTTP/2.
func (w *responseState) wrap() http.ResponseWriter {
	_, flush := w.ResponseWriter.(http.Flusher)
	_, hijack := w.ResponseWriter.(http.Hijacker)
	push, _ := w.ResponseWriter.(http.Pusher)
	if flush {
		stream := streamWriter{w}
		switch {
		case hijack && push != nil:
			return struct {
				streamWriter
				http.Hijacker
				http.Pusher
			}{stream, hijacker{w}, push}
		case hijack:
			return struct {
				streamWriter
				http.Hijacker
			}{stream, hijacker{w}}
		case push != nil:
			return struct {
				streamWriter
				http.Pusher
			}{stream, push}
		default:
			return stream
		}
	}
	switch {
	case hijack && push != nil:
		return struct {
			*responseState
			http.Hijacker
			http.Pusher
		}{w, hijacker{w}, push}
	case hijack:
		return struct {
			*responseState
			http.Hijacker
		}{w, hijacker{w}}
	case push != nil:
		return struct {
			*responseState
			http.Pusher
		}{w, push}
	default:
		return w
	}
}

// Recover logs a panic once and sends a JSON 500 if the response is still
// replaceable. Otherwise net/http must abort the connection or HTTP/2 stream.
func Recover(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state := &responseState{ResponseWriter: w}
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
			if state.started {
				panic(http.ErrAbortHandler)
			}
			w.Header().Del("Content-Length")
			w.Header().Del("Content-Encoding")
			Error(w, http.StatusInternalServerError, CodeInternalError)
		}()
		next.ServeHTTP(state.wrap(), r)
	})
}
