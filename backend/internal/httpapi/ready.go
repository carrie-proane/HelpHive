package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"
)

// Ready reports whether the Go server can reach PostgreSQL.
func Ready(pool *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status := http.StatusServiceUnavailable
		database := "unconfigured"
		if pool != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()

			database = "unavailable"
			if err := pool.PingContext(ctx); err == nil {
				status = http.StatusOK
				database = "reachable"
			}
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(struct {
			OK       bool   `json:"ok"`
			Database string `json:"database"`
		}{OK: status == http.StatusOK, Database: database})
	}
}
