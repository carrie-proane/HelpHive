package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path"
	"slices"

	"github.com/carrie-proane/HelpHive/backend"
)

const (
	baselineMigration = "migrations/202606150000_create_schema.sql"
	bootstrapLock     = int64(202606150000)
)

// Bootstrap applies pending migrations and optional demo data in one transaction.
func Bootstrap(ctx context.Context, pool *sql.DB, seedDemo bool) error {
	files, err := migrationFiles()
	if err != nil {
		return err
	}
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin database setup: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", bootstrapLock); err != nil {
		return fmt.Errorf("lock database setup: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			filename TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`); err != nil {
		return fmt.Errorf("create schema migration history: %w", err)
	}

	for _, file := range files {
		if err := applyMigration(ctx, tx, file); err != nil {
			return err
		}
	}
	if seedDemo {
		if err := seedDemoData(ctx, tx); err != nil {
			return fmt.Errorf("seed demo data: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit database setup: %w", err)
	}
	return nil
}

func applyMigration(ctx context.Context, tx *sql.Tx, file string) error {
	name := path.Base(file)
	var applied bool
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE filename = $1)
	`, name).Scan(&applied)
	if err != nil {
		return fmt.Errorf("check migration %s: %w", name, err)
	}
	if applied {
		return nil
	}

	query, err := helphive.DatabaseAssets.ReadFile(file)
	if err != nil {
		return fmt.Errorf("read migration %s: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx, string(query)); err != nil {
		return fmt.Errorf("apply migration %s: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations (filename) VALUES ($1)", name); err != nil {
		return fmt.Errorf("record migration %s: %w", name, err)
	}
	return nil
}

// SchemaReady reports whether this build's migrations have all committed.
func SchemaReady(ctx context.Context, pool *sql.DB) bool {
	files, err := migrationFiles()
	if err != nil {
		return false
	}
	names := make([]string, len(files))
	for i, file := range files {
		names[i] = path.Base(file)
	}
	var applied int
	err = pool.QueryRowContext(ctx, `
		SELECT count(*) FROM schema_migrations WHERE filename = ANY($1::text[])
	`, names).Scan(&applied)
	return err == nil && applied == len(names)
}

func migrationFiles() ([]string, error) {
	files, err := fs.Glob(helphive.DatabaseAssets, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	start := slices.Index(files, baselineMigration)
	if start < 0 {
		return nil, fmt.Errorf("missing schema baseline %s", baselineMigration)
	}
	return files[start:], nil
}
