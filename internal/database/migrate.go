package database

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

const migrationAdvisoryLock int64 = 731942681

func MigrateUp(ctx context.Context, pool *pgxpool.Pool) error {
	return migrateUp(ctx, pool, migrationFiles)
}
func MigrateDownOne(ctx context.Context, pool *pgxpool.Pool) error {
	return migrateDownOne(ctx, pool, migrationFiles)
}

type migrationFile struct {
	version int64
	name    string
}

func migrationUpFiles(files fs.FS) ([]migrationFile, error) {
	entries, err := fs.ReadDir(files, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	migrations := make([]migrationFile, 0, len(entries))
	seen := make(map[int64]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".up.sql") {
			continue
		}
		version, err := migrationVersion(entry.Name())
		if err != nil {
			return nil, err
		}
		if previous, exists := seen[version]; exists {
			return nil, fmt.Errorf("duplicate migration version %d: %s and %s", version, previous, entry.Name())
		}
		seen[version] = entry.Name()
		migrations = append(migrations, migrationFile{version: version, name: entry.Name()})
	}
	sort.Slice(migrations, func(i, j int) bool { return migrations[i].version < migrations[j].version })
	return migrations, nil
}

func migrationDownFile(files fs.FS, version int64) (string, error) {
	entries, err := fs.ReadDir(files, "migrations")
	if err != nil {
		return "", fmt.Errorf("read migrations: %w", err)
	}
	var found string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".down.sql") {
			continue
		}
		candidate, err := migrationVersion(entry.Name())
		if err != nil {
			return "", err
		}
		if candidate != version {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("duplicate down migrations for version %d: %s and %s", version, found, entry.Name())
		}
		found = entry.Name()
	}
	if found == "" {
		return "", fmt.Errorf("no down migration for version %d", version)
	}
	return found, nil
}

func migrateUp(ctx context.Context, pool *pgxpool.Pool, files fs.FS) error {
	migrations, err := migrationUpFiles(files)
	if err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version BIGINT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create migration ledger: %w", err)
	}
	for _, migration := range migrations {
		version, name := migration.version, migration.name
		sql, err := fs.ReadFile(files, "migrations/"+name)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", version, err)
		}
		if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrationAdvisoryLock); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("lock migration runner: %w", err)
		}
		var exists bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)", version).Scan(&exists); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("check migration %d: %w", version, err)
		}
		if exists {
			_ = tx.Rollback(ctx)
			continue
		}
		if _, err = tx.Exec(ctx, string(sql)); err == nil {
			_, err = tx.Exec(ctx, "INSERT INTO schema_migrations(version) VALUES($1)", version)
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply migration %d: %w", version, err)
		}
		if err = tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %d: %w", version, err)
		}
	}
	return nil
}

func migrateDownOne(ctx context.Context, pool *pgxpool.Pool, files fs.FS) error {
	if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version BIGINT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create migration ledger: %w", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin rollback: %w", err)
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrationAdvisoryLock); err != nil {
		_ = tx.Rollback(ctx)
		return fmt.Errorf("lock migration runner: %w", err)
	}
	var version int64
	err = tx.QueryRow(ctx, "SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1").Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		_ = tx.Rollback(ctx)
		return nil
	}
	if err != nil {
		_ = tx.Rollback(ctx)
		return fmt.Errorf("read latest migration: %w", err)
	}
	down, err := migrationDownFile(files, version)
	if err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	sql, err := fs.ReadFile(files, "migrations/"+down)
	if err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	if _, err = tx.Exec(ctx, string(sql)); err == nil {
		_, err = tx.Exec(ctx, "DELETE FROM schema_migrations WHERE version=$1", version)
	}
	if err != nil {
		_ = tx.Rollback(ctx)
		return fmt.Errorf("rollback migration %d: %w", version, err)
	}
	return tx.Commit(ctx)
}

func migrationVersion(name string) (int64, error) {
	parts := strings.SplitN(name, "_", 2)
	if len(parts) != 2 || parts[1] == "" {
		return 0, fmt.Errorf("invalid migration filename %q", name)
	}
	version, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || version <= 0 {
		return 0, fmt.Errorf("invalid migration filename %q", name)
	}
	return version, nil
}
