package postgres

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"math"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

const retryInterval = 500 * time.Millisecond

var validSchema = regexp.MustCompile("^[a-z_][a-z0-9_]*$")

func validateSchema(schema string) error {
	if !validSchema.MatchString(schema) {
		return fmt.Errorf("postgres: invalid schema %q", schema)
	}
	return nil
}

// Open creates a lazily connecting pool whose sessions use schema as
// search_path. The schema may not exist yet: the first migration creates it.
func Open(ctx context.Context, databaseURL, schema string) (*pgxpool.Pool, error) {
	if err := validateSchema(schema); err != nil {
		return nil, err
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// The parse error echoes parts of the connection string.
		return nil, errors.New("postgres: cannot parse DATABASE_URL")
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: create pool: %w", err)
	}
	return pool, nil
}

func WaitReady(ctx context.Context, pool *pgxpool.Pool) error {
	for {
		err := pool.Ping(ctx)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("postgres: not ready: %w", err)
		case <-time.After(retryInterval):
		}
	}
}

func VersionTable(schema string) string {
	return "public.goose_" + schema
}

// Migrate applies all pending migrations from migrations and returns the
// names of the applied files. The version table lives outside schema so that
// the first migration can create schema itself.
func Migrate(ctx context.Context, pool *pgxpool.Pool, schema string, migrations fs.FS) ([]string, error) {
	if err := validateSchema(schema); err != nil {
		return nil, err
	}
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(migrationLockID(schema)))
	if err != nil {
		return nil, fmt.Errorf("postgres: create migration locker: %w", err)
	}
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations,
		goose.WithTableName(VersionTable(schema)),
		goose.WithSessionLocker(locker),
	)
	if err != nil {
		return nil, fmt.Errorf("postgres: load migrations: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return nil, fmt.Errorf("postgres: apply migrations: %w", err)
	}
	applied := make([]string, 0, len(results))
	for _, r := range results {
		applied = append(applied, r.Source.Path)
	}
	return applied, nil
}

func migrationLockID(schema string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(VersionTable(schema)))
	// Mask to non-negative 63-bit integer to avoid gosec G115 overflow.
	return int64(h.Sum64() & math.MaxInt64)
}
