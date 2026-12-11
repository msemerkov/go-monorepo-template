package migrations_test

import (
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"example.com/acme/services/example/internal/migrations"
)

const service = "example"

var migrationName = regexp.MustCompile(`^[0-9]{5}_[a-z0-9_]+\.sql$`)

func TestFirstMigrationCreatesSchema(t *testing.T) {
	data, err := fs.ReadFile(migrations.FS, "00001_create_schema.sql")
	if err != nil {
		t.Fatalf("00001_create_schema.sql is not embedded: %v", err)
	}
	up, down, ok := strings.Cut(string(data), "-- +goose Down")
	if !ok || !strings.Contains(up, "-- +goose Up") {
		t.Fatalf("00001_create_schema.sql lacks goose Up/Down sections:\n%s", data)
	}
	if !strings.Contains(up, "CREATE SCHEMA "+service+";") {
		t.Errorf("up section does not create schema %s:\n%s", service, up)
	}
	if !strings.Contains(down, "DROP SCHEMA "+service+";") {
		t.Errorf("down section does not drop schema %s:\n%s", service, down)
	}
}

func TestMigrationsAreSequential(t *testing.T) {
	if err := validateMigrations(migrations.FS); err != nil {
		t.Fatal(err)
	}
}

func validateMigrations(fsys fs.FS) error {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return fmt.Errorf("read migrations dir: %w", err)
	}
	if len(entries) == 0 {
		return fmt.Errorf("no migrations embedded")
	}
	for i, e := range entries {
		name := e.Name()
		if e.IsDir() {
			return fmt.Errorf("unexpected directory %q in migrations", name)
		}
		if !migrationName.MatchString(name) {
			return fmt.Errorf("unexpected migration file name %q", name)
		}
		version, err := strconv.Atoi(name[:5])
		if err != nil {
			return fmt.Errorf("parse migration version from %q: %w", name, err)
		}
		if want := i + 1; version != want {
			return fmt.Errorf("migration %q has version %05d, want %05d", name, version, want)
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return fmt.Errorf("read migration %q: %w", name, err)
		}
		up, _, ok := strings.Cut(string(data), "-- +goose Down")
		if !ok || !strings.Contains(up, "-- +goose Up") {
			return fmt.Errorf("migration %q lacks '-- +goose Up' and '-- +goose Down' sections", name)
		}
	}
	return nil
}

func TestValidateMigrations(t *testing.T) {
	validSQL := "-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n"
	tests := []struct {
		name    string
		fsys    fstest.MapFS
		wantErr bool
	}{
		{
			name: "valid sequential 1..2",
			fsys: fstest.MapFS{
				"00001_init.sql":      {Data: []byte(validSQL)},
				"00002_add_table.sql": {Data: []byte(validSQL)},
			},
		},
		{
			name:    "empty fs",
			fsys:    fstest.MapFS{},
			wantErr: true,
		},
		{
			name: "unexpected filename",
			fsys: fstest.MapFS{
				"readme.txt": {Data: []byte("hi")},
			},
			wantErr: true,
		},
		{
			name: "starts at zero",
			fsys: fstest.MapFS{
				"00000_init.sql": {Data: []byte(validSQL)},
			},
			wantErr: true,
		},
		{
			name: "starts at two",
			fsys: fstest.MapFS{
				"00002_init.sql": {Data: []byte(validSQL)},
			},
			wantErr: true,
		},
		{
			name: "gap 1 to 3",
			fsys: fstest.MapFS{
				"00001_init.sql": {Data: []byte(validSQL)},
				"00003_next.sql": {Data: []byte(validSQL)},
			},
			wantErr: true,
		},
		{
			name: "duplicate prefix 00001",
			fsys: fstest.MapFS{
				"00001_alpha.sql": {Data: []byte(validSQL)},
				"00001_bravo.sql": {Data: []byte(validSQL)},
			},
			wantErr: true,
		},
		{
			name: "missing goose Up",
			fsys: fstest.MapFS{
				"00001_init.sql": {Data: []byte("-- +goose Down\nSELECT 1;\n")},
			},
			wantErr: true,
		},
		{
			name: "missing goose Down",
			fsys: fstest.MapFS{
				"00001_init.sql": {Data: []byte("-- +goose Up\nSELECT 1;\n")},
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMigrations(tt.fsys)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateMigrations() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
