package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
)

// Ready reports PostgreSQL reachability and schema readiness.
func Ready(pool *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status := http.StatusServiceUnavailable
		database := "unconfigured"
		schemaReady := false
		if pool != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()

			database = "unavailable"
			if err := pool.PingContext(ctx); err == nil {
				database = "reachable"
				schemaReady = postgres.SchemaReady(ctx, pool)
				if schemaReady {
					status = http.StatusOK
				}
			}
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(struct {
			OK          bool   `json:"ok"`
			Database    string `json:"database"`
			SchemaReady bool   `json:"schemaReady"`
		}{OK: status == http.StatusOK, Database: database, SchemaReady: schemaReady})
	}
}
