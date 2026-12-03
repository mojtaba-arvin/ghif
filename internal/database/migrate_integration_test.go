package database

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMigrationsAndObjectMetadata(t *testing.T) {
	url := os.Getenv("GHIF_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("GHIF_TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("ghif_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = MigrateDownOne(ctx, pool); err != nil {
		t.Fatalf("down on empty database: %v", err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- MigrateUp(ctx, pool)
		}()
	}
	wg.Wait()
	close(errs)
	for migrateErr := range errs {
		if migrateErr != nil {
			t.Fatalf("concurrent migrate-up: %v", migrateErr)
		}
	}
	if err = MigrateUp(ctx, pool); err != nil {
		t.Fatalf("repeat migrate-up must be idempotent: %v", err)
	}
	var count int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	expected := 0
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".up.sql") {
			expected++
		}
	}
	if count != expected {
		t.Fatalf("got %d migrations, want %d embedded up migrations", count, expected)
	}
	record := ObjectRecord{Key: "integration/object-1", Size: 4, ContentType: "audio/test", SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", ETag: "etag"}
	if err = RecordObject(ctx, pool, record); err != nil {
		t.Fatal(err)
	}
	got, err := GetObjectRecord(ctx, pool, record.Key)
	if err != nil {
		t.Fatal(err)
	}
	if got.Size != record.Size || got.ContentType != record.ContentType || got.SHA256 != record.SHA256 {
		t.Fatalf("metadata mismatch: %+v", got)
	}
	if err = DeleteObjectRecord(ctx, pool, record.Key); err != nil {
		t.Fatal(err)
	}
	if err = MigrateDownOne(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err = MigrateUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
}
