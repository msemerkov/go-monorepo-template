package postgres_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/acme/pkg/postgres"
	"example.com/acme/pkg/testenv"
)

func randomName(t *testing.T) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "test_" + hex.EncodeToString(b)
}

// dropTestObjects removes only the random schema and its goose table.
func dropTestObjects(t *testing.T, url, name string) {
	t.Helper()
	if !strings.HasPrefix(name, "test_") {
		t.Fatalf("refusing to drop non-test name %q", name)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		pool, err := pgxpool.New(ctx, url)
		if err != nil {
			t.Errorf("cleanup pool: %v", err)
			return
		}
		defer pool.Close()
		for _, stmt := range []string{
			"DROP SCHEMA IF EXISTS " + name + " CASCADE",
			"DROP TABLE IF EXISTS public.goose_" + name,
		} {
			if _, err := pool.Exec(ctx, stmt); err != nil {
				t.Errorf("cleanup %q: %v", stmt, err)
			}
		}
	})
}

func open(t *testing.T, url, schema string) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := postgres.Open(ctx, url, schema)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := postgres.WaitReady(ctx, pool); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
	return pool
}

func closedAddr(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestVersionTable(t *testing.T) {
	if got := postgres.VersionTable("alpha"); got != "public.goose_alpha" {
		t.Errorf("VersionTable(alpha) = %q", got)
	}
}

func TestOpenRejectsBadURLWithoutEchoingIt(t *testing.T) {
	const secret = "pg-secret-31337" //nolint:gosec // G101: fake credential in a test fixture
	_, err := postgres.Open(context.Background(), "postgres://user:"+secret+"@localhost:99999/db", "alpha")
	if err == nil {
		t.Fatal("Open accepted an invalid URL")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error %q leaks the password", err.Error())
	}
}

func TestWaitReadyDeadline(t *testing.T) {
	ctx := context.Background()
	pool, err := postgres.Open(ctx, "postgres://user:pass@"+closedAddr(t)+"/db?sslmode=disable&connect_timeout=1", "alpha")
	if err != nil {
		t.Fatalf("Open must be lazy, got %v", err)
	}
	t.Cleanup(pool.Close)

	waitCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = postgres.WaitReady(waitCtx, pool)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("WaitReady succeeded against a closed port")
	}
	if !strings.Contains(err.Error(), "not ready") {
		t.Errorf("error = %v", err)
	}
	if elapsed < time.Second {
		t.Errorf("WaitReady gave up after %v, before the deadline", elapsed)
	}
	if elapsed > 3*time.Second {
		t.Errorf("WaitReady overran the deadline: %v", elapsed)
	}
}

func TestOpenSetsSearchPath(t *testing.T) {
	url := testenv.URL(t, "TEST_DATABASE_URL")
	name := randomName(t)
	pool := open(t, url, name)

	var searchPath string
	if err := pool.QueryRow(context.Background(), "SELECT current_setting('search_path')").Scan(&searchPath); err != nil {
		t.Fatalf("query search_path: %v", err)
	}
	if searchPath != name {
		t.Errorf("search_path = %q, want %q", searchPath, name)
	}
}

func migrationsFS(schema string) fstest.MapFS {
	return fstest.MapFS{
		"00001_create_schema.sql": {Data: []byte("-- +goose Up\nCREATE SCHEMA " + schema + ";\n\n-- +goose Down\nDROP SCHEMA " + schema + ";\n")},
		"00002_items.sql":         {Data: []byte("-- +goose Up\nCREATE TABLE items (id bigint PRIMARY KEY, name text NOT NULL);\n\n-- +goose Down\nDROP TABLE items;\n")},
	}
}

func TestMigrate(t *testing.T) {
	url := testenv.URL(t, "TEST_DATABASE_URL")
	name := randomName(t)
	dropTestObjects(t, url, name)
	pool := open(t, url, name)
	ctx := context.Background()
	migrations := migrationsFS(name)

	applied, err := postgres.Migrate(ctx, pool, name, migrations)
	if err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if want := []string{"00001_create_schema.sql", "00002_items.sql"}; !slices.Equal(applied, want) {
		t.Errorf("applied = %v, want %v", applied, want)
	}

	var schemaExists bool
	if err := pool.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = $1)", name,
	).Scan(&schemaExists); err != nil {
		t.Fatal(err)
	}
	if !schemaExists {
		t.Errorf("schema %s was not created", name)
	}

	var itemsSchema string
	if err := pool.QueryRow(ctx,
		"SELECT table_schema FROM information_schema.tables WHERE table_name = 'items' AND table_schema = $1", name,
	).Scan(&itemsSchema); err != nil {
		t.Fatalf("unqualified table items is not in schema %s: %v", name, err)
	}

	var versionTableSchema string
	if err := pool.QueryRow(ctx,
		"SELECT table_schema FROM information_schema.tables WHERE table_name = $1", "goose_"+name,
	).Scan(&versionTableSchema); err != nil {
		t.Fatalf("version table goose_%s not found: %v", name, err)
	}
	if versionTableSchema != "public" {
		t.Errorf("version table is in schema %q, want public", versionTableSchema)
	}
	var maxVersion int64
	if err := pool.QueryRow(ctx, "SELECT max(version_id) FROM "+postgres.VersionTable(name)).Scan(&maxVersion); err != nil {
		t.Fatal(err)
	}
	if maxVersion != 2 {
		t.Errorf("max version = %d, want 2", maxVersion)
	}

	if _, err := pool.Exec(ctx, "INSERT INTO items (id, name) VALUES (1, 'kept')"); err != nil {
		t.Fatalf("insert through search_path: %v", err)
	}

	again, err := postgres.Migrate(ctx, pool, name, migrations)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if len(again) != 0 {
		t.Errorf("second Migrate applied %v, want nothing", again)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+name+".items").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("second Migrate changed data: %d rows", count)
	}
}

func TestMigrateAppliesOnlyNewMigrations(t *testing.T) {
	url := testenv.URL(t, "TEST_DATABASE_URL")
	name := randomName(t)
	dropTestObjects(t, url, name)
	pool := open(t, url, name)
	ctx := context.Background()

	first := fstest.MapFS{"00001_create_schema.sql": migrationsFS(name)["00001_create_schema.sql"]}
	if applied, err := postgres.Migrate(ctx, pool, name, first); err != nil || !slices.Equal(applied, []string{"00001_create_schema.sql"}) {
		t.Fatalf("first Migrate = %v, %v", applied, err)
	}

	applied, err := postgres.Migrate(ctx, pool, name, migrationsFS(name))
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if !slices.Equal(applied, []string{"00002_items.sql"}) {
		t.Errorf("applied = %v, want [00002_items.sql]", applied)
	}
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", name+".items").Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Errorf("%s.items was not created", name)
	}
}

func TestMigrateIndependentChains(t *testing.T) {
	url := testenv.URL(t, "TEST_DATABASE_URL")
	a, b := randomName(t), randomName(t)
	dropTestObjects(t, url, a)
	dropTestObjects(t, url, b)
	ctx := context.Background()

	if _, err := postgres.Migrate(ctx, open(t, url, a), a, migrationsFS(a)); err != nil {
		t.Fatalf("Migrate %s: %v", a, err)
	}
	applied, err := postgres.Migrate(ctx, open(t, url, b), b, migrationsFS(b))
	if err != nil {
		t.Fatalf("Migrate %s: %v", b, err)
	}
	if len(applied) != 2 {
		t.Errorf("chain %s applied %v, want both migrations", b, applied)
	}
}

func TestMigrateErrors(t *testing.T) {
	url := testenv.URL(t, "TEST_DATABASE_URL")

	t.Run("broken sql", func(t *testing.T) {
		name := randomName(t)
		dropTestObjects(t, url, name)
		migrations := fstest.MapFS{
			"00001_create_schema.sql": migrationsFS(name)["00001_create_schema.sql"],
			"00002_broken.sql":        {Data: []byte("-- +goose Up\nCREATE TABLE broken (;\n")},
		}
		if _, err := postgres.Migrate(context.Background(), open(t, url, name), name, migrations); err == nil {
			t.Error("Migrate succeeded with broken SQL")
		}
	})

	t.Run("duplicate versions", func(t *testing.T) {
		name := randomName(t)
		dropTestObjects(t, url, name)
		migrations := fstest.MapFS{
			"00001_create_schema.sql": migrationsFS(name)["00001_create_schema.sql"],
			"00001_other.sql":         {Data: []byte("-- +goose Up\nSELECT 1;\n")},
		}
		if _, err := postgres.Migrate(context.Background(), open(t, url, name), name, migrations); err == nil {
			t.Error("Migrate accepted two migrations with the same number")
		}
	})
}
