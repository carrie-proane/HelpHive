package httpapi

import (
	"database/sql"
	"net/http"
	"os"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
)

// NewRouter registers the endpoints served by the Go backend.
func NewRouter(public *os.Root, pool *sql.DB, sessions *account.Sessions, runtime dispatch.Runtime) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", Health)
	mux.HandleFunc("GET /api/ready", Ready(pool))
	registerAccountRoutes(mux, sessions)
	registerIntakeRoutes(mux, pool, sessions)
	registerTaskRoutes(mux, pool, sessions)
	registerDispatchRoutes(mux, pool, sessions, runtime)
	registerDashboardRoutes(mux, pool, sessions)
	registerCoordinationRoutes(mux, pool, sessions)
	registerCSRRoutes(mux, pool, sessions)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /", servePublicFiles(public))
	return mux
}
