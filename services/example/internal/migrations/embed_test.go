package migrations_test

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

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
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no migrations embedded")
	}
	seen := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if !migrationName.MatchString(name) {
			t.Errorf("unexpected migration file name %q", name)
			continue
		}
		version := name[:5]
		if prev, ok := seen[version]; ok {
			t.Errorf("migrations %s and %s share version %s", prev, name, version)
		}
		seen[version] = name
	}
}
