package httpapi

import (
	"database/sql"
	"net/http"
	"os"
)

// NewRouter registers the endpoints served by the Go backend.
func NewRouter(public *os.Root, pool *sql.DB) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", Health)
	mux.HandleFunc("GET /api/ready", Ready(pool))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /", servePublicFiles(public))
	return mux
}
