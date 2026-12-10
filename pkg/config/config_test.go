package config_test

import (
	"bytes"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"example.com/acme/pkg/config"
)

var dbServices = []string{"example"}

var upstreamVars = []string{"EXAMPLE_URL"}

var internalKey = strings.Repeat("i", 32)

func env(m map[string]string) func(string) string {
	return func(name string) string { return m[name] }
}

func gatewayEnv() map[string]string {
	return map[string]string{
		"EXAMPLE_URL":       "https://example.test:8081",
		"INTERNAL_AUTH_KEY": internalKey,
	}
}

func dbEnv() map[string]string {
	return map[string]string{ //nolint:gosec // G101: fake credential in a test fixture
		"DATABASE_URL":      "postgres://user:secret@localhost:5432/db?sslmode=disable",
		"NATS_URL":          "nats://localhost:4222",
		"INTERNAL_AUTH_KEY": internalKey,
	}
}

func with(base map[string]string, kv ...string) map[string]string {
	m := maps.Clone(base)
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

func configError(t *testing.T, err error) *config.Error {
	t.Helper()
	if err == nil {
		t.Fatal("expected a config error, got nil")
	}
	var ce *config.Error
	if !errors.As(err, &ce) {
		t.Fatalf("error %T %v is not *config.Error", err, err)
	}
	return ce
}

func problemNames(ce *config.Error) []string {
	names := make([]string, len(ce.Problems))
	for i, p := range ce.Problems {
		names[i] = p.Name
	}
	return names
}

func TestUpstreamsAlphabetical(t *testing.T) {
	if len(config.Upstreams) == 0 || !slices.IsSorted(config.Upstreams) {
		t.Errorf("Upstreams = %v, want a non-empty alphabetical list", config.Upstreams)
	}
	if slices.Contains(config.Upstreams, config.Gateway) {
		t.Errorf("Upstreams = %v, must not contain %s", config.Upstreams, config.Gateway)
	}
}

func TestHasDatabase(t *testing.T) {
	if config.HasDatabase(config.Gateway) {
		t.Error("HasDatabase(gateway) = true, want false")
	}
	for _, svc := range dbServices {
		if !config.HasDatabase(svc) {
			t.Errorf("HasDatabase(%s) = false, want true", svc)
		}
	}
}

func TestLoadServeGatewayDefaults(t *testing.T) {
	cfg, err := config.LoadServe(config.Gateway, env(gatewayEnv()))
	if err != nil {
		t.Fatalf("LoadServe: %v", err)
	}
	if cfg.Service != "gateway" {
		t.Errorf("Service = %q", cfg.Service)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.AppEnv != "dev" {
		t.Errorf("AppEnv = %q, want dev", cfg.AppEnv)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want info", cfg.LogLevel)
	}
	if cfg.SentryDSN != "" {
		t.Errorf("SentryDSN = %q, want empty", cfg.SentryDSN)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 10s", cfg.ShutdownTimeout)
	}
	if cfg.UpstreamTimeout != 2*time.Second {
		t.Errorf("UpstreamTimeout = %v, want 2s", cfg.UpstreamTimeout)
	}
	if cfg.DatabaseURL != "" || cfg.NATSURL != "" {
		t.Errorf("gateway got DatabaseURL=%q NATSURL=%q, want empty", cfg.DatabaseURL, cfg.NATSURL)
	}
	if !bytes.Equal(cfg.InternalAuthKey, []byte(internalKey)) {
		t.Errorf("InternalAuthKey = %q, want %q", cfg.InternalAuthKey, internalKey)
	}
	if cfg.RateLimitTrustedProxies != 1 {
		t.Errorf("RateLimitTrustedProxies = %d, want 1", cfg.RateLimitTrustedProxies)
	}
	want := []config.Upstream{
		{Name: "example", URL: "https://example.test:8081"},
	}
	if !slices.Equal(cfg.Upstreams, want) {
		t.Errorf("Upstreams = %v, want %v", cfg.Upstreams, want)
	}
}

func TestLoadServeGatewayIgnoresDatabaseVars(t *testing.T) {
	cfg, err := config.LoadServe(config.Gateway, env(with(gatewayEnv(), "DATABASE_URL", "mysql://x", "NATS_URL", "http://x")))
	if err != nil {
		t.Fatalf("LoadServe: %v", err)
	}
	if cfg.DatabaseURL != "" || cfg.NATSURL != "" {
		t.Errorf("gateway got DatabaseURL=%q NATSURL=%q, want empty", cfg.DatabaseURL, cfg.NATSURL)
	}
}

func TestLoadServeDatabaseServiceDefaults(t *testing.T) {
	wantAddr := map[string]string{
		"example": ":8081",
	}
	for _, svc := range dbServices {
		t.Run(svc, func(t *testing.T) {
			cfg, err := config.LoadServe(svc, env(dbEnv()))
			if err != nil {
				t.Fatalf("LoadServe: %v", err)
			}
			if cfg.Service != svc {
				t.Errorf("Service = %q, want %q", cfg.Service, svc)
			}
			if cfg.HTTPAddr != wantAddr[svc] {
				t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, wantAddr[svc])
			}
			if cfg.AppEnv != "dev" || cfg.LogLevel != slog.LevelInfo || cfg.SentryDSN != "" {
				t.Errorf("AppEnv=%q LogLevel=%v SentryDSN=%q, want dev/info/empty", cfg.AppEnv, cfg.LogLevel, cfg.SentryDSN)
			}
			if cfg.ShutdownTimeout != 10*time.Second {
				t.Errorf("ShutdownTimeout = %v, want 10s", cfg.ShutdownTimeout)
			}
			if cfg.DatabaseURL != dbEnv()["DATABASE_URL"] {
				t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
			}
			if cfg.NATSURL != "nats://localhost:4222" {
				t.Errorf("NATSURL = %q", cfg.NATSURL)
			}
			if len(cfg.Upstreams) != 0 || cfg.UpstreamTimeout != 0 {
				t.Errorf("Upstreams=%v UpstreamTimeout=%v, want none", cfg.Upstreams, cfg.UpstreamTimeout)
			}
			if !bytes.Equal(cfg.InternalAuthKey, []byte(internalKey)) {
				t.Errorf("InternalAuthKey = %q, want %q", cfg.InternalAuthKey, internalKey)
			}
			if cfg.RateLimitTrustedProxies != 0 {
				t.Errorf("RateLimitTrustedProxies = %d, want 0", cfg.RateLimitTrustedProxies)
			}
		})
	}
}

func TestLoadServeDatabaseServiceIgnoresGatewayVars(t *testing.T) {
	cfg, err := config.LoadServe("example", env(with(dbEnv(), "EXAMPLE_URL", "ftp://bad", "UPSTREAM_TIMEOUT", "-1s")))
	if err != nil {
		t.Fatalf("LoadServe: %v", err)
	}
	if len(cfg.Upstreams) != 0 {
		t.Errorf("Upstreams = %v, want none", cfg.Upstreams)
	}
}

func TestLoadServeExplicitValues(t *testing.T) {
	cfg, err := config.LoadServe("example", env(with(dbEnv(),
		"HTTP_ADDR", "127.0.0.1:9000",
		"APP_ENV", "prod",
		"LOG_LEVEL", "debug",
		"SENTRY_DSN", "https://public@sentry.example.com/42",
		"SHUTDOWN_TIMEOUT", "1m30s",
	)))
	if err != nil {
		t.Fatalf("LoadServe: %v", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:9000" {
		t.Errorf("HTTPAddr = %q", cfg.HTTPAddr)
	}
	if cfg.AppEnv != "prod" {
		t.Errorf("AppEnv = %q", cfg.AppEnv)
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v", cfg.LogLevel)
	}
	if cfg.SentryDSN != "https://public@sentry.example.com/42" {
		t.Errorf("SentryDSN = %q", cfg.SentryDSN)
	}
	if cfg.ShutdownTimeout != 90*time.Second {
		t.Errorf("ShutdownTimeout = %v", cfg.ShutdownTimeout)
	}

	gw, err := config.LoadServe(config.Gateway, env(with(gatewayEnv(),
		"UPSTREAM_TIMEOUT", "750ms",
		"RATE_LIMIT_TRUSTED_PROXIES", "3",
	)))
	if err != nil {
		t.Fatalf("LoadServe gateway: %v", err)
	}
	if gw.UpstreamTimeout != 750*time.Millisecond {
		t.Errorf("UpstreamTimeout = %v", gw.UpstreamTimeout)
	}
	if gw.RateLimitTrustedProxies != 3 {
		t.Errorf("RateLimitTrustedProxies = %d, want 3", gw.RateLimitTrustedProxies)
	}
}

func TestLoadServeLogLevels(t *testing.T) {
	levels := map[string]slog.Level{
		"debug": slog.LevelDebug,
		"info":  slog.LevelInfo,
		"warn":  slog.LevelWarn,
		"error": slog.LevelError,
	}
	for value, want := range levels {
		cfg, err := config.LoadServe("example", env(with(dbEnv(), "LOG_LEVEL", value)))
		if err != nil {
			t.Fatalf("LOG_LEVEL=%s: %v", value, err)
		}
		if cfg.LogLevel != want {
			t.Errorf("LOG_LEVEL=%s: LogLevel = %v, want %v", value, cfg.LogLevel, want)
		}
	}
}

// validity covers the config rules for one variable at a time on top of an
// otherwise valid environment.
func TestLoadServeValidity(t *testing.T) {
	type check struct {
		service string
		name    string
		valid   []string
		invalid []string
	}
	checks := []check{
		{
			service: "example", name: "HTTP_ADDR",
			valid:   []string{":8080", "0.0.0.0:1", "localhost:65535", "[::1]:9000", "127.0.0.1:443"},
			invalid: []string{"8080", "localhost", ":0", ":65536", ":-1", ":abc", "host:", "a:b:c"},
		},
		{
			service: "example", name: "APP_ENV",
			valid:   []string{"dev", "prod"},
			invalid: []string{"production", "DEV", "test", " dev"},
		},
		{
			service: "example", name: "LOG_LEVEL",
			valid:   []string{"debug", "info", "warn", "error"},
			invalid: []string{"warning", "INFO", "trace", "fatal"},
		},
		{
			service: "example", name: "SENTRY_DSN",
			valid:   []string{"https://public@sentry.example.com/1", "http://key:secret@localhost:9000/7"},
			invalid: []string{"not a dsn", "ftp://key@sentry.example.com/1", "https://sentry.example.com/1", "https://key@sentry.example.com"},
		},
		{
			service: "example", name: "SHUTDOWN_TIMEOUT",
			valid:   []string{"1s", "500ms", "2m"},
			invalid: []string{"0", "0s", "-1s", "10", "abc"},
		},
		{
			service: "example", name: "DATABASE_URL",
			valid:   []string{"postgres://u:p@h:5432/db", "postgresql://h/db?sslmode=disable"},
			invalid: []string{"mysql://h/db", "http://h/db", "localhost:5432", "h/db", "://bad"},
		},
		{
			service: "example", name: "NATS_URL",
			valid:   []string{"nats://h:4222", "tls://h:4222"},
			invalid: []string{"http://h:4222", "h:4222", "://bad"},
		},
		{
			service: config.Gateway, name: "UPSTREAM_TIMEOUT",
			valid:   []string{"2s", "100ms"},
			invalid: []string{"0", "-2s", "2", "soon"},
		},
		{
			service: config.Gateway, name: "RATE_LIMIT_TRUSTED_PROXIES",
			valid:   []string{"0", "1", "3"},
			invalid: []string{"-1", "1.5", "one", " 1"},
		},
	}
	for _, svc := range []string{config.Gateway, "example"} {
		checks = append(checks, check{
			service: svc, name: "INTERNAL_AUTH_KEY",
			valid:   []string{strings.Repeat("k", 32), strings.Repeat("k", 64), strings.Repeat("ж", 16)},
			invalid: []string{strings.Repeat("k", 31), strings.Repeat("ж", 15), "short"},
		})
	}
	for _, v := range upstreamVars {
		checks = append(checks, check{
			service: config.Gateway, name: v,
			valid:   []string{"http://svc:8081", "https://svc.example", "http://127.0.0.1:9000/"},
			invalid: []string{"ftp://svc:8081", "svc:8081", "http://", "http:///path", "://bad", "nats://svc:4222"},
		})
	}

	for _, c := range checks {
		base := dbEnv()
		if c.service == config.Gateway {
			base = gatewayEnv()
		}
		for _, value := range c.valid {
			t.Run(c.name+"/valid/"+value, func(t *testing.T) {
				if _, err := config.LoadServe(c.service, env(with(base, c.name, value))); err != nil {
					t.Errorf("%s=%q rejected: %v", c.name, value, err)
				}
			})
		}
		for _, value := range c.invalid {
			t.Run(c.name+"/invalid/"+value, func(t *testing.T) {
				_, err := config.LoadServe(c.service, env(with(base, c.name, value)))
				ce := configError(t, err)
				if got := problemNames(ce); !slices.Equal(got, []string{c.name}) {
					t.Fatalf("problems = %v, want [%s]", got, c.name)
				}
				if ce.Problems[0].Missing {
					t.Errorf("%s=%q reported as missing, want invalid", c.name, value)
				}
				if !slices.Equal(ce.Invalid(), []string{c.name}) || len(ce.Missing()) != 0 {
					t.Errorf("Invalid()=%v Missing()=%v", ce.Invalid(), ce.Missing())
				}
			})
		}
	}
}

func TestLoadServeGatewayMissingRequired(t *testing.T) {
	_, err := config.LoadServe(config.Gateway, env(nil))
	ce := configError(t, err)
	want := slices.Concat(upstreamVars, []string{"INTERNAL_AUTH_KEY"})
	if got := problemNames(ce); !slices.Equal(got, want) {
		t.Errorf("problems = %v, want %v", got, want)
	}
	if !slices.Equal(ce.Missing(), want) {
		t.Errorf("Missing() = %v, want %v", ce.Missing(), want)
	}
	if len(ce.Invalid()) != 0 {
		t.Errorf("Invalid() = %v, want none", ce.Invalid())
	}
	for _, name := range want {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err.Error(), name)
		}
	}
}

func TestLoadServeDatabaseServiceMissingRequired(t *testing.T) {
	for _, svc := range dbServices {
		t.Run(svc, func(t *testing.T) {
			_, err := config.LoadServe(svc, env(nil))
			ce := configError(t, err)
			want := []string{"DATABASE_URL", "NATS_URL", "INTERNAL_AUTH_KEY"}
			if got := ce.Missing(); !slices.Equal(got, want) {
				t.Errorf("Missing() = %v, want %v", got, want)
			}
			if len(ce.Invalid()) != 0 {
				t.Errorf("Invalid() = %v, want none", ce.Invalid())
			}
		})
	}
}

func TestLoadServeAllProblemsInTableOrder(t *testing.T) {
	const dbSecret = "db-password-0451"
	const dsnSecret = "dsn-key-0451" //nolint:gosec // G101: fake credential in a test fixture
	const shortKey = "short-internal-key-0451"

	t.Run("database service", func(t *testing.T) {
		_, err := config.LoadServe("example", env(map[string]string{
			"HTTP_ADDR":         "nope",
			"APP_ENV":           "staging",
			"LOG_LEVEL":         "verbose",
			"SENTRY_DSN":        "https://" + dsnSecret + "@sentry.example.com",
			"SHUTDOWN_TIMEOUT":  "-5s",
			"DATABASE_URL":      "mysql://user:" + dbSecret + "@db/app",
			"INTERNAL_AUTH_KEY": shortKey,
		}))
		ce := configError(t, err)
		want := []string{"HTTP_ADDR", "APP_ENV", "LOG_LEVEL", "SENTRY_DSN", "SHUTDOWN_TIMEOUT", "DATABASE_URL", "NATS_URL", "INTERNAL_AUTH_KEY"}
		if got := problemNames(ce); !slices.Equal(got, want) {
			t.Errorf("problems = %v, want %v", got, want)
		}
		if got := ce.Missing(); !slices.Equal(got, []string{"NATS_URL"}) {
			t.Errorf("Missing() = %v", got)
		}
		if got := ce.Invalid(); !slices.Equal(got, slices.Concat(want[:6], []string{"INTERNAL_AUTH_KEY"})) {
			t.Errorf("Invalid() = %v", got)
		}
		msg := err.Error()
		assertOrdered(t, msg, want)
		for _, secret := range []string{dbSecret, dsnSecret, shortKey, "mysql://"} {
			if strings.Contains(msg, secret) {
				t.Errorf("error %q leaks %q", msg, secret)
			}
		}
	})

	t.Run("gateway", func(t *testing.T) {
		vars := map[string]string{
			"HTTP_ADDR":                  ":99999",
			"APP_ENV":                    "qa",
			"LOG_LEVEL":                  "loud",
			"SENTRY_DSN":                 "ftp://" + dsnSecret + "@sentry.example.com/1",
			"SHUTDOWN_TIMEOUT":           "never",
			"UPSTREAM_TIMEOUT":           "0s",
			"INTERNAL_AUTH_KEY":          shortKey,
			"RATE_LIMIT_TRUSTED_PROXIES": "-1",
		}
		for _, v := range upstreamVars {
			vars[v] = "grpc://svc:1"
		}
		missing := upstreamVars[len(upstreamVars)-1]
		vars[missing] = ""
		_, err := config.LoadServe(config.Gateway, env(vars))
		ce := configError(t, err)
		want := slices.Concat(
			[]string{"HTTP_ADDR", "APP_ENV", "LOG_LEVEL", "SENTRY_DSN", "SHUTDOWN_TIMEOUT"},
			upstreamVars,
			[]string{"UPSTREAM_TIMEOUT", "INTERNAL_AUTH_KEY", "RATE_LIMIT_TRUSTED_PROXIES"},
		)
		if got := problemNames(ce); !slices.Equal(got, want) {
			t.Errorf("problems = %v, want %v", got, want)
		}
		if got := ce.Missing(); !slices.Equal(got, []string{missing}) {
			t.Errorf("Missing() = %v", got)
		}
		assertOrdered(t, err.Error(), want)
		for _, secret := range []string{dsnSecret, shortKey} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error %q leaks %q", err.Error(), secret)
			}
		}
	})
}

func TestLoadServeErrorNeverContainsSecretValues(t *testing.T) {
	const dbURL = "postgres://user:valid-secret-77@localhost/db" //nolint:gosec // G101: fake credential in a test fixture
	const dsn = "https://valid-dsn-key-77@sentry.example.com/3"
	const validKey = "valid-internal-auth-key-000000000077"
	_, err := config.LoadServe("example", env(map[string]string{
		"DATABASE_URL":      dbURL,
		"SENTRY_DSN":        dsn,
		"INTERNAL_AUTH_KEY": validKey,
		"HTTP_ADDR":         "bad",
	}))
	ce := configError(t, err)
	if got := problemNames(ce); !slices.Equal(got, []string{"HTTP_ADDR", "NATS_URL"}) {
		t.Errorf("problems = %v, want [HTTP_ADDR NATS_URL]", got)
	}
	for _, secret := range []string{"valid-secret-77", "valid-dsn-key-77", validKey, dbURL, dsn} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q leaks %q", err.Error(), secret)
		}
	}
}

func TestLoadServeKeysRequiredAndServiceSpecificVarsIgnored(t *testing.T) {
	for _, svc := range append([]string{config.Gateway}, dbServices...) {
		t.Run(svc+"/missing key", func(t *testing.T) {
			base := dbEnv()
			if svc == config.Gateway {
				base = gatewayEnv()
			}
			noInternal := maps.Clone(base)
			delete(noInternal, "INTERNAL_AUTH_KEY")
			_, err := config.LoadServe(svc, env(noInternal))
			ce := configError(t, err)
			if got := ce.Missing(); !slices.Equal(got, []string{"INTERNAL_AUTH_KEY"}) || len(ce.Invalid()) != 0 {
				t.Errorf("without INTERNAL_AUTH_KEY: Missing()=%v Invalid()=%v", got, ce.Invalid())
			}
		})
	}
	if _, err := config.LoadServe("example", env(with(dbEnv(), "RATE_LIMIT_TRUSTED_PROXIES", "-1"))); err != nil {
		t.Errorf("example read gateway-only RATE_LIMIT_TRUSTED_PROXIES: %v", err)
	}
}

func TestErrorFormat(t *testing.T) {
	err := &config.Error{Problems: []config.Problem{
		{Name: "HTTP_ADDR"},
		{Name: "DATABASE_URL", Missing: true},
	}}
	if got, want := err.Error(), "config: HTTP_ADDR invalid, DATABASE_URL missing"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if got := err.Missing(); !slices.Equal(got, []string{"DATABASE_URL"}) {
		t.Errorf("Missing() = %v", got)
	}
	if got := err.Invalid(); !slices.Equal(got, []string{"HTTP_ADDR"}) {
		t.Errorf("Invalid() = %v", got)
	}
}

func TestLoadMigrate(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		cfg, err := config.LoadMigrate("example", env(map[string]string{ //nolint:gosec // G101: fake credential in a test fixture
			"DATABASE_URL": "postgresql://u:p@h/db",
			"APP_ENV":      "prod",
			"LOG_LEVEL":    "warn",
			"SENTRY_DSN":   "https://public@sentry.example.com/1",
		}))
		if err != nil {
			t.Fatalf("LoadMigrate: %v", err)
		}
		if cfg.Service != "example" || cfg.DatabaseURL != "postgresql://u:p@h/db" || cfg.AppEnv != "prod" || //nolint:gosec // G101: fake credential in a test fixture
			cfg.LogLevel != slog.LevelWarn || cfg.SentryDSN != "https://public@sentry.example.com/1" {
			t.Errorf("unexpected config %+v", cfg)
		}
	})

	t.Run("defaults", func(t *testing.T) {
		cfg, err := config.LoadMigrate("example", env(map[string]string{"DATABASE_URL": "postgres://h/db"}))
		if err != nil {
			t.Fatalf("LoadMigrate: %v", err)
		}
		if cfg.AppEnv != "dev" || cfg.LogLevel != slog.LevelInfo || cfg.SentryDSN != "" {
			t.Errorf("unexpected defaults %+v", cfg)
		}
	})

	t.Run("ignores serve-only variables", func(t *testing.T) {
		cfg, err := config.LoadMigrate("example", env(map[string]string{
			"DATABASE_URL":               "postgres://h/db",
			"HTTP_ADDR":                  "bad",
			"SHUTDOWN_TIMEOUT":           "bad",
			"NATS_URL":                   "bad",
			"UPSTREAM_TIMEOUT":           "bad",
			"INTERNAL_AUTH_KEY":          "short",
			"RATE_LIMIT_TRUSTED_PROXIES": "-1",
		}))
		if err != nil {
			t.Fatalf("LoadMigrate: %v", err)
		}
		if cfg.NATSURL != "" || cfg.HTTPAddr != "" || len(cfg.InternalAuthKey) != 0 || cfg.RateLimitTrustedProxies != 0 {
			t.Errorf("migrate read serve-only variables: %+v", cfg)
		}
	})

	t.Run("missing database url", func(t *testing.T) {
		_, err := config.LoadMigrate("example", env(nil))
		ce := configError(t, err)
		if got := problemNames(ce); !slices.Equal(got, []string{"DATABASE_URL"}) {
			t.Errorf("problems = %v", got)
		}
		if !ce.Problems[0].Missing {
			t.Error("DATABASE_URL should be reported as missing")
		}
	})

	t.Run("all invalid in table order", func(t *testing.T) {
		_, err := config.LoadMigrate("example", env(map[string]string{ //nolint:gosec // G101: fake credential in a test fixture
			"DATABASE_URL": "mysql://user:migrate-secret@h/db",
			"APP_ENV":      "stage",
			"LOG_LEVEL":    "all",
			"SENTRY_DSN":   "https://migrate-dsn-secret@sentry.example.com",
		}))
		ce := configError(t, err)
		want := []string{"APP_ENV", "LOG_LEVEL", "SENTRY_DSN", "DATABASE_URL"}
		if got := problemNames(ce); !slices.Equal(got, want) {
			t.Errorf("problems = %v, want %v", got, want)
		}
		if !slices.Equal(ce.Invalid(), want) {
			t.Errorf("Invalid() = %v", ce.Invalid())
		}
		for _, secret := range []string{"migrate-secret", "migrate-dsn-secret"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error %q leaks %q", err.Error(), secret)
			}
		}
	})
}

func assertOrdered(t *testing.T, msg string, names []string) {
	t.Helper()
	pos := -1
	for _, name := range names {
		i := strings.Index(msg, name+" ")
		if i < 0 {
			t.Errorf("error %q does not name %s", msg, name)
			continue
		}
		if i <= pos {
			t.Errorf("error %q names %s out of table order", msg, name)
		}
		pos = i
	}
}
