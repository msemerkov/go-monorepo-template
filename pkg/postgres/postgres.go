package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

const retryInterval = 500 * time.Millisecond

// Open creates a lazily connecting pool whose sessions use schema as
// search_path. The schema may not exist yet: the first migration creates it.
func Open(ctx context.Context, databaseURL, schema string) (*pgxpool.Pool, error) {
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
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations,
		goose.WithTableName(VersionTable(schema)),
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
