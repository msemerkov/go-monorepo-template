package postgres_test

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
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

func TestOpenAndMigrateRejectInvalidSchema(t *testing.T) {
	invalid := []string{"", "bad-name", "1abc", "a; DROP TABLE x", "UPPER", "a.b"}
	ctx := context.Background()
	migrations := migrationsFS("alpha")
	for _, schema := range invalid {
		t.Run(fmt.Sprintf("schema_%q", schema), func(t *testing.T) {
			if pool, err := postgres.Open(ctx, "postgres://127.0.0.1:1/db", schema); err == nil {
				pool.Close()
				t.Errorf("Open(%q) = nil error, want error", schema)
			}
			if _, err := postgres.Migrate(ctx, nil, schema, migrations); err == nil {
				t.Errorf("Migrate(%q) = nil error, want error", schema)
			}
		})
	}
}

func TestMigrateConcurrentSameSchema(t *testing.T) {
	url := testenv.URL(t, "TEST_DATABASE_URL")
	name := randomName(t)
	dropTestObjects(t, url, name)

	const workers = 3
	pools := make([]*pgxpool.Pool, workers)
	for i := range workers {
		pools[i] = open(t, url, name)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	type result struct {
		applied []string
		err     error
	}
	results := make(chan result, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(p *pgxpool.Pool) {
			defer wg.Done()
			<-start
			applied, err := postgres.Migrate(ctx, p, name, migrationsFS(name))
			results <- result{applied: applied, err: err}
		}(pools[i])
	}
	close(start)
	wg.Wait()
	close(results)

	var nonEmpty int
	for r := range results {
		if r.err != nil {
			t.Errorf("concurrent Migrate error: %v", r.err)
		}
		if len(r.applied) > 0 {
			nonEmpty++
		}
	}
	if nonEmpty != 1 {
		t.Errorf("%d workers applied migrations, want exactly 1", nonEmpty)
	}
}

func randomLockKey(t *testing.T) int64 {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	// Keep positive 63-bit key to avoid sign ambiguity in SQL literals.
	return int64(binary.BigEndian.Uint64(b[:]) >> 1)
}

func waitForTable(t *testing.T, pool *pgxpool.Pool, qualifiedName string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var exists bool
		if err := pool.QueryRow(context.Background(), "SELECT to_regclass($1) IS NOT NULL", qualifiedName).Scan(&exists); err == nil && exists {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("table %s did not appear before timeout", qualifiedName)
}

func waitForUngrantedAdvisoryLock(t *testing.T, pool *pgxpool.Pool, lockKey int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var waiting bool
		err := pool.QueryRow(context.Background(),
			"SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND ((classid::bigint << 32) | (objid::bigint & x'ffffffff'::bigint)) = $1)",
			lockKey,
		).Scan(&waiting)
		if err == nil && waiting {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected ungranted advisory lock %d before timeout", lockKey)
}

func TestMigrateAdvisoryLockSerializesAndIsolates(t *testing.T) {
	url := testenv.URL(t, "TEST_DATABASE_URL")
	a, b := randomName(t), randomName(t)
	dropTestObjects(t, url, a)
	dropTestObjects(t, url, b)
	ctx := context.Background()

	gateKey := randomLockKey(t)
	gatePool := open(t, url, a)
	gateConn, err := gatePool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer gateConn.Release()
	if _, err := gateConn.Exec(ctx, "SELECT pg_advisory_lock($1)", gateKey); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = gateConn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", gateKey)
	}()

	migA := fstest.MapFS{
		"00001_create_schema.sql": migrationsFS(a)["00001_create_schema.sql"],
		"00002_mark.sql":          {Data: []byte("-- +goose Up\nCREATE TABLE started (id int);\n")},
		"00003_gate.sql":          {Data: []byte(fmt.Sprintf("-- +goose Up\nSELECT pg_advisory_lock(%d);\nSELECT pg_advisory_unlock(%d);\nCREATE TABLE after_gate (id int);\n", gateKey, gateKey))},
	}

	type res struct {
		applied []string
		err     error
	}
	firstCtx, firstCancel := context.WithTimeout(ctx, 30*time.Second)
	defer firstCancel()
	poolA1 := open(t, url, a)
	firstDone := make(chan res, 1)
	go func() {
		applied, err := postgres.Migrate(firstCtx, poolA1, a, migA)
		firstDone <- res{applied: applied, err: err}
	}()
	waitForTable(t, gatePool, a+".started")
	waitForUngrantedAdvisoryLock(t, gatePool, gateKey)

	// Distinct schema must not block while schema a is migrating.
	migCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if appliedB, err := postgres.Migrate(migCtx, open(t, url, b), b, migrationsFS(b)); err != nil || len(appliedB) != 2 {
		t.Fatalf("distinct schema Migrate = %v, %v; want 2 migrations without blocking", appliedB, err)
	}

	secondCtx, secondCancel := context.WithTimeout(ctx, 30*time.Second)
	defer secondCancel()
	poolA2 := open(t, url, a)
	secondDone := make(chan res, 1)
	go func() {
		applied, err := postgres.Migrate(secondCtx, poolA2, a, migA)
		secondDone <- res{applied: applied, err: err}
	}()
	select {
	case r := <-secondDone:
		t.Fatalf("second Migrate completed while first held lock: applied=%v err=%v", r.applied, r.err)
	case <-time.After(200 * time.Millisecond):
	}

	if _, err := gateConn.Exec(ctx, "SELECT pg_advisory_unlock($1)", gateKey); err != nil {
		t.Fatal(err)
	}
	r1 := <-firstDone
	r2 := <-secondDone
	if r1.err != nil || r2.err != nil {
		t.Fatalf("serialized Migrate errors: first=%v second=%v", r1.err, r2.err)
	}
	if len(r1.applied) != 3 || len(r2.applied) != 0 {
		t.Errorf("applied = first:%v second:%v, want 3 and 0", r1.applied, r2.applied)
	}
}
