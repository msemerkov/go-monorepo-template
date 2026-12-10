package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"example.com/acme/pkg/httpx"
)

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 60 * time.Second
)

type ReadyFunc func(ctx context.Context) error

func Health(mux *http.ServeMux, ready ReadyFunc) {
	mux.HandleFunc("/healthz", httpx.Method(http.MethodGet, func(w http.ResponseWriter, _ *http.Request) {
		httpx.OK(w)
	}))
	mux.HandleFunc("/readyz", httpx.Method(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		if err := ready(r.Context()); err != nil {
			httpx.Error(w, http.StatusServiceUnavailable, httpx.CodeNotReady)
			return
		}
		httpx.OK(w)
	}))
}

func New(handler http.Handler) *http.Server {
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return &http.Server{
		Handler:           handler,
		Protocols:         &protocols,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
}

// Serve serves handler on ln until ctx is done, then stops accepting
// connections and waits up to shutdownTimeout for in-flight requests. It
// returns an error only when serving fails before ctx is done.
func Serve(ctx context.Context, logger *slog.Logger, ln net.Listener, handler http.Handler, shutdownTimeout time.Duration) error {
	srv := New(handler)
	if logger != nil {
		srv.ErrorLog = slog.NewLogLogger(logger.Handler(), slog.LevelWarn)
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ln)
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("graceful shutdown did not finish in time", slog.Duration("timeout", shutdownTimeout), slog.Any("error", err))
		_ = srv.Close()
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		logger.Warn("http server stopped with error", slog.Any("error", err))
	}
	return nil
}
