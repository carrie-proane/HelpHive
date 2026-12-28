// Package postgres opens the connection pool used by HelpHive.
package postgres

import (
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Open creates a pool. Connections are established on demand.
// An empty URL leaves PostgreSQL unconfigured.
func Open(databaseURL string) (*sql.DB, error) {
	if databaseURL == "" {
		return nil, nil
	}

	config, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("could not configure PostgreSQL; check DATABASE_URL")
	}
	// Bound each replica's share of the database and reuse warm connections.
	pool := stdlib.OpenDB(*config)
	pool.SetMaxOpenConns(20)
	pool.SetMaxIdleConns(5)
	pool.SetConnMaxIdleTime(5 * time.Minute)
	pool.SetConnMaxLifetime(30 * time.Minute)
	return pool, nil
}
