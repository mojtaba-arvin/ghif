package database

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestMigrationUpFilesRejectDuplicateVersions(t *testing.T) {
	files := fstest.MapFS{
		"migrations/000039_mobile_kpi.up.sql":   &fstest.MapFile{Data: []byte("SELECT 1;")},
		"migrations/000039_remote_abuse.up.sql": &fstest.MapFile{Data: []byte("SELECT 1;")},
	}
	if _, err := migrationUpFiles(files); err == nil || !strings.Contains(err.Error(), "duplicate migration version 39") {
		t.Fatalf("duplicate migration versions must fail before applying SQL, got %v", err)
	}
}

func TestMigrationUpFilesSortsByNumericVersion(t *testing.T) {
	files := fstest.MapFS{
		"migrations/000040_telemetry.up.sql": &fstest.MapFile{Data: []byte("SELECT 2;")},
		"migrations/000039_abuse.up.sql":     &fstest.MapFile{Data: []byte("SELECT 1;")},
	}
	migrations, err := migrationUpFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	if len(migrations) != 2 || migrations[0].version != 39 || migrations[1].version != 40 {
		t.Fatalf("unexpected migration order: %+v", migrations)
	}
}

func TestMigrationDownFileRejectsDuplicateVersions(t *testing.T) {
	files := fstest.MapFS{
		"migrations/000039_mobile_kpi.down.sql":   &fstest.MapFile{Data: []byte("SELECT 1;")},
		"migrations/000039_remote_abuse.down.sql": &fstest.MapFile{Data: []byte("SELECT 1;")},
	}
	if _, err := migrationDownFile(files, 39); err == nil || !strings.Contains(err.Error(), "duplicate down migrations for version 39") {
		t.Fatalf("duplicate down migrations must fail, got %v", err)
	}
}
