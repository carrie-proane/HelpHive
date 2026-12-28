package postgres

import (
	"context"
	"os"
	"testing"
	"time"
)

// Exercise the upgrade path independently of a fresh seed. Temporary tables
// shadow the regular ones and the entire transaction is rolled back.
func TestLegacyRewardsMigration(t *testing.T) {
	url := os.Getenv("HELPHIVE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("run make integration for the PostgreSQL upgrade test")
	}
	pool, err := Open(url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `
 CREATE TEMP TABLE users(id text PRIMARY KEY, email text NOT NULL);
 CREATE TEMP TABLE schema_migrations(filename text PRIMARY KEY);
 SET LOCAL search_path=pg_temp;
 INSERT INTO users VALUES ('existing','existing@example.test');
 `)
	if err != nil {
		t.Fatal(err)
	}
	const file = "migrations/202612180006_add_user_rewards.sql"
	if err := applyMigration(ctx, tx, file); err != nil {
		t.Fatal(err)
	}
	var empty bool
	if err := tx.QueryRowContext(ctx, "SELECT points=0 AND badges='{}'::text[] FROM users WHERE email='existing@example.test'").Scan(&empty); err != nil || !empty {
		t.Fatalf("legacy defaults %t, err %v", empty, err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET points=42, badges=ARRAY['first']"); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(ctx, tx, file); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	if err := tx.QueryRowContext(ctx, "SELECT points=42 AND badges=ARRAY['first'] FROM users WHERE id='existing'").Scan(&preserved); err != nil || !preserved {
		t.Fatalf("retained rewards %t, err %v", preserved, err)
	}
}
