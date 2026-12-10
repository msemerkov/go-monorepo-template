package config

import (
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
)

const Gateway = "gateway"

// Upstreams lists every service but gateway, in alphabetical order.
var Upstreams = []string{"example"}

func HasDatabase(service string) bool {
	return service != Gateway
}

var defaultHTTPAddrs = map[string]string{
	"gateway": ":8080",
	"example": ":8081",
}

var logLevels = map[string]slog.Level{
	"debug": slog.LevelDebug,
	"info":  slog.LevelInfo,
	"warn":  slog.LevelWarn,
	"error": slog.LevelError,
}

const (
	defaultAppEnv                  = "dev"
	defaultLogLevel                = slog.LevelInfo
	defaultShutdownTimeout         = 10 * time.Second
	defaultUpstreamTimeout         = 2 * time.Second
	defaultRateLimitTrustedProxies = 1

	minKeyBytes         = 32
	internalAuthKeyName = "INTERNAL_AUTH_KEY"
)

type Upstream struct {
	Name string
	URL  string
}

type Config struct {
	Service                 string
	HTTPAddr                string
	AppEnv                  string
	LogLevel                slog.Level
	SentryDSN               string
	ShutdownTimeout         time.Duration
	DatabaseURL             string
	NATSURL                 string
	Upstreams               []Upstream
	UpstreamTimeout         time.Duration
	InternalAuthKey         []byte
	RateLimitTrustedProxies int
}

type Problem struct {
	Name    string
	Missing bool
}

type Error struct {
	Problems []Problem
}

func (e *Error) Error() string {
	parts := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		state := "invalid"
		if p.Missing {
			state = "missing"
		}
		parts[i] = p.Name + " " + state
	}
	return "config: " + strings.Join(parts, ", ")
}

func (e *Error) Missing() []string {
	return e.names(true)
}

func (e *Error) Invalid() []string {
	return e.names(false)
}

func (e *Error) names(missing bool) []string {
	names := []string{}
	for _, p := range e.Problems {
		if p.Missing == missing {
			names = append(names, p.Name)
		}
	}
	return names
}

// LoadServe reads the variables the serve subcommand of service needs. On
// failure it returns *Error together with a Config whose invalid fields hold
// their defaults.
func LoadServe(service string, getenv func(string) string) (Config, error) {
	r := reader{getenv: getenv}
	cfg := Config{Service: service}
	cfg.HTTPAddr = r.httpAddr(defaultHTTPAddrs[service])
	cfg.AppEnv = r.appEnv()
	cfg.LogLevel = r.logLevel()
	cfg.SentryDSN = r.sentryDSN()
	cfg.ShutdownTimeout = r.duration("SHUTDOWN_TIMEOUT", defaultShutdownTimeout)
	if !HasDatabase(service) {
		for _, name := range Upstreams {
			cfg.Upstreams = append(cfg.Upstreams, Upstream{
				Name: name,
				URL:  r.httpURL(strings.ToUpper(name) + "_URL"),
			})
		}
		cfg.UpstreamTimeout = r.duration("UPSTREAM_TIMEOUT", defaultUpstreamTimeout)
	} else {
		cfg.DatabaseURL = r.databaseURL()
		cfg.NATSURL = r.natsURL()
	}
	cfg.InternalAuthKey = r.key(internalAuthKeyName)
	if service == Gateway {
		cfg.RateLimitTrustedProxies = r.integer("RATE_LIMIT_TRUSTED_PROXIES", defaultRateLimitTrustedProxies, 0)
	}
	return cfg, r.err()
}

func LoadMigrate(service string, getenv func(string) string) (Config, error) {
	r := reader{getenv: getenv}
	cfg := Config{Service: service}
	cfg.AppEnv = r.appEnv()
	cfg.LogLevel = r.logLevel()
	cfg.SentryDSN = r.sentryDSN()
	cfg.DatabaseURL = r.databaseURL()
	return cfg, r.err()
}

type reader struct {
	getenv   func(string) string
	problems []Problem
}

func (r *reader) err() error {
	if len(r.problems) == 0 {
		return nil
	}
	return &Error{Problems: r.problems}
}

func (r *reader) missing(name string) {
	r.problems = append(r.problems, Problem{Name: name, Missing: true})
}

func (r *reader) invalid(name string) {
	r.problems = append(r.problems, Problem{Name: name})
}

func (r *reader) httpAddr(def string) string {
	const name = "HTTP_ADDR"
	v := r.getenv(name)
	if v == "" {
		return def
	}
	_, portStr, err := net.SplitHostPort(v)
	if err != nil {
		r.invalid(name)
		return def
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		r.invalid(name)
		return def
	}
	return v
}

func (r *reader) appEnv() string {
	const name = "APP_ENV"
	switch v := r.getenv(name); v {
	case "":
		return defaultAppEnv
	case "dev", "prod":
		return v
	default:
		r.invalid(name)
		return defaultAppEnv
	}
}

func (r *reader) logLevel() slog.Level {
	const name = "LOG_LEVEL"
	v := r.getenv(name)
	if v == "" {
		return defaultLogLevel
	}
	level, ok := logLevels[v]
	if !ok {
		r.invalid(name)
		return defaultLogLevel
	}
	return level
}

func (r *reader) sentryDSN() string {
	const name = "SENTRY_DSN"
	v := r.getenv(name)
	if v == "" {
		return ""
	}
	if _, err := sentry.NewDsn(v); err != nil {
		r.invalid(name)
		return ""
	}
	return v
}

func (r *reader) duration(name string, def time.Duration) time.Duration {
	v := r.getenv(name)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		r.invalid(name)
		return def
	}
	return d
}

func (r *reader) httpURL(name string) string {
	v, u := r.requiredURL(name, "http", "https")
	if u == nil {
		return ""
	}
	if u.Hostname() == "" {
		r.invalid(name)
		return ""
	}
	return v
}

func (r *reader) databaseURL() string {
	v, _ := r.requiredURL("DATABASE_URL", "postgres", "postgresql")
	return v
}

func (r *reader) natsURL() string {
	v, _ := r.requiredURL("NATS_URL", "nats", "tls")
	return v
}

func (r *reader) requiredURL(name string, schemes ...string) (string, *url.URL) {
	v := r.getenv(name)
	if v == "" {
		r.missing(name)
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || !slices.Contains(schemes, u.Scheme) {
		r.invalid(name)
		return "", nil
	}
	return v, u
}

func (r *reader) key(name string) []byte {
	v := r.getenv(name)
	switch {
	case v == "":
		r.missing(name)
		return nil
	case len(v) < minKeyBytes:
		r.invalid(name)
		return nil
	}
	return []byte(v)
}

func (r *reader) integer(name string, def, minimum int) int {
	v := r.getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < minimum {
		r.invalid(name)
		return def
	}
	return n
}
