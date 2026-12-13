// Package postgres opens the connection pool used by HelpHive.
package postgres

import (
	"database/sql"
	"errors"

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
	return stdlib.OpenDB(*config), nil
}
