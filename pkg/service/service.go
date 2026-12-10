package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpchealth"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"

	"example.com/acme/pkg/config"
	"example.com/acme/pkg/httpx"
	"example.com/acme/pkg/internalauth"
	"example.com/acme/pkg/natsx"
	"example.com/acme/pkg/observability"
	"example.com/acme/pkg/postgres"
	"example.com/acme/pkg/server"
	"example.com/acme/pkg/systeminfo"
)

const (
	startupTimeout       = 10 * time.Second
	readinessPingTimeout = time.Second
	flushTimeout         = 2 * time.Second
	maxConnectReadBytes  = 4 << 20
)

type Spec struct {
	Name       string
	Migrations fs.FS
	// Start runs after the dependencies are ready and before Routes. ctx
	// carries the shared startup deadline and must not be kept after Start
	// returns.
	Start  func(ctx context.Context, rt Runtime) error
	Routes func(mux *http.ServeMux, rt Runtime)
}

type Runtime struct {
	Config         config.Config
	Logger         *slog.Logger
	DB             *pgxpool.Pool
	NATS           *nats.Conn
	HandlerOptions []connect.HandlerOption
}

func Main(spec Spec) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := Run(ctx, spec, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// Run executes the subcommand in args and returns the process exit code.
// Cancelling ctx triggers a graceful shutdown of serve.
func Run(ctx context.Context, spec Spec, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	command := "serve"
	if len(args) > 0 {
		command = args[0]
	}
	if len(args) > 1 {
		return usage(spec, stderr)
	}
	switch command {
	case "serve":
		return serve(ctx, spec, getenv, stdout)
	case "migrate":
		if !config.HasDatabase(spec.Name) {
			_, _ = fmt.Fprintf(stderr, "%s: у сервиса нет БД\n", spec.Name)
			return 2
		}
		return migrate(ctx, spec, getenv, stdout)
	default:
		return usage(spec, stderr)
	}
}

func usage(spec Spec, stderr io.Writer) int {
	commands := "serve|migrate"
	if !config.HasDatabase(spec.Name) {
		commands = "serve"
	}
	_, _ = fmt.Fprintf(stderr, "использование: %s [%s]\n", spec.Name, commands)
	return 2
}

// ConnectOptions recovers panics in Connect handlers: the client gets
// CodeInternal and the panic is logged at error level.
func ConnectOptions(logger *slog.Logger) []connect.HandlerOption {
	return []connect.HandlerOption{
		connect.WithReadMaxBytes(maxConnectReadBytes),
		connect.WithRecover(func(ctx context.Context, spec connect.Spec, _ http.Header, rec any) error {
			logger.ErrorContext(ctx, "connect handler panic",
				slog.String("panic", fmt.Sprint(rec)),
				slog.String("procedure", spec.Procedure),
				slog.String("stack", string(debug.Stack())),
			)
			return connect.NewError(connect.CodeInternal, errors.New("internal error"))
		}),
	}
}

func serve(ctx context.Context, spec Spec, getenv func(string) string, stdout io.Writer) int {
	cfg, cfgErr := config.LoadServe(spec.Name, getenv)
	logger, ok := initObservability(spec.Name, cfg, cfgErr, stdout)
	defer observability.Flush(flushTimeout)
	if !ok {
		return 1
	}

	startCtx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()

	rt := Runtime{Config: cfg, Logger: logger, HandlerOptions: ConnectOptions(logger)}
	ready := func(context.Context) error { return nil }
	if config.HasDatabase(spec.Name) {
		pool, err := postgres.Open(startCtx, cfg.DatabaseURL, spec.Name)
		if err != nil {
			logger.Error("postgres is not available", slog.Any("error", err))
			return 1
		}
		defer pool.Close()
		if err := postgres.WaitReady(startCtx, pool); err != nil {
			logger.Error("postgres is not available", slog.Any("error", err))
			return 1
		}
		nc, err := natsx.Connect(startCtx, cfg.NATSURL, spec.Name)
		if err != nil {
			logger.Error("nats is not available", slog.Any("error", err))
			return 1
		}
		defer nc.Close()
		rt.DB, rt.NATS = pool, nc
		ready = func(ctx context.Context) error {
			pingCtx, cancel := context.WithTimeout(ctx, readinessPingTimeout)
			defer cancel()
			if err := pool.Ping(pingCtx); err != nil {
				return err
			}
			return natsx.Ready(nc)
		}
	}

	if err := start(startCtx, spec, rt); err != nil {
		logger.Error("start failed", slog.Any("error", err))
		return 1
	}

	mux := http.NewServeMux()
	server.Health(mux, ready)
	mux.Handle(grpchealth.NewHandler(healthChecker{ready: ready}, rt.HandlerOptions...))
	mux.Handle(systeminfo.NewHandler(spec.Name, rt.HandlerOptions...))
	if spec.Routes != nil {
		spec.Routes(mux, rt)
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cfg.HTTPAddr)
	if err != nil {
		logger.Error("cannot listen", slog.String("addr", cfg.HTTPAddr), slog.Any("error", err))
		return 1
	}
	logger.Info("listening", slog.String("addr", ln.Addr().String()), slog.String("commit", systeminfo.BuildCommit()))
	if err := server.Serve(ctx, logger, ln, httpx.Recover(logger, protect(spec.Name, cfg, logger, mux)), cfg.ShutdownTimeout); err != nil {
		logger.Error("http server failed", slog.Any("error", err))
		return 1
	}
	logger.Info("stopped")
	return 0
}

// start gives up on spec.Start when ctx is done, so a Start that never
// returns fails at the startup deadline instead of hanging the process.
func start(ctx context.Context, spec Spec, rt Runtime) error {
	if spec.Start == nil {
		return nil
	}
	done := make(chan error, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				done <- fmt.Errorf("start panic: %v", rec)
			}
		}()
		done <- spec.Start(ctx, rt)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// protect requires an internal assertion on every service but gateway, which
// faces the browser.
func protect(name string, cfg config.Config, logger *slog.Logger, h http.Handler) http.Handler {
	if name == config.Gateway {
		return h
	}
	return internalauth.Middleware(cfg.InternalAuthKey, name, nowUTC, logger, h)
}

func nowUTC() time.Time {
	return time.Now().UTC()
}

func migrate(ctx context.Context, spec Spec, getenv func(string) string, stdout io.Writer) int {
	cfg, cfgErr := config.LoadMigrate(spec.Name, getenv)
	logger, ok := initObservability(spec.Name, cfg, cfgErr, stdout)
	defer observability.Flush(flushTimeout)
	if !ok {
		return 1
	}

	startCtx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	pool, err := postgres.Open(startCtx, cfg.DatabaseURL, spec.Name)
	if err != nil {
		logger.Error("postgres is not available", slog.Any("error", err))
		return 1
	}
	defer pool.Close()
	if err := postgres.WaitReady(startCtx, pool); err != nil {
		logger.Error("postgres is not available", slog.Any("error", err))
		return 1
	}

	applied, err := postgres.Migrate(ctx, pool, spec.Name, spec.Migrations)
	if err != nil {
		logger.Error("migrations failed", slog.Any("error", err))
		return 1
	}
	logger.Info("migrations applied", slog.Any("applied", applied))
	return 0
}

func initObservability(name string, cfg config.Config, cfgErr error, w io.Writer) (*slog.Logger, bool) {
	logger, err := observability.Init(observability.Options{
		Component: name,
		Version:   systeminfo.BuildVersion(),
		Env:       cfg.AppEnv,
		Level:     cfg.LogLevel,
		SentryDSN: cfg.SentryDSN,
		Writer:    w,
	})
	if cfgErr != nil {
		attrs := []any{slog.Any("error", cfgErr)}
		var ce *config.Error
		if errors.As(cfgErr, &ce) {
			attrs = append(attrs, slog.Any("missing", ce.Missing()), slog.Any("invalid", ce.Invalid()))
		}
		logger.Error("invalid configuration", attrs...)
		return logger, false
	}
	if err != nil {
		logger.Error("observability init failed", slog.Any("error", err))
		return logger, false
	}
	return logger, true
}

type healthChecker struct {
	ready server.ReadyFunc
}

func (c healthChecker) Check(ctx context.Context, _ *grpchealth.CheckRequest) (*grpchealth.CheckResponse, error) {
	status := grpchealth.StatusServing
	if c.ready(ctx) != nil {
		status = grpchealth.StatusNotServing
	}
	return &grpchealth.CheckResponse{Status: status}, nil
}
