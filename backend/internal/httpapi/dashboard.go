package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/overview"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
)

func registerDashboardRoutes(mux *http.ServeMux, pool *sql.DB, sessions *account.Sessions) {
	if pool == nil {
		sessions = nil
	}
	store := postgres.NewDashboardStore(pool, overview.LoadTrends())
	mux.HandleFunc("GET /api/overview", dashboardEndpoint(sessions, false, store.Metrics))
	mux.HandleFunc("GET /api/issues", dashboardEndpoint(sessions, false, store.Issues))
	type alertsResponse struct {
		Alerts []overview.Alert `json:"alerts"`
	}
	mux.HandleFunc("GET /api/alerts", dashboardEndpoint(sessions, false, func(ctx context.Context, now time.Time) (alertsResponse, error) {
		alerts, err := store.Alerts(ctx, now)
		return alertsResponse{Alerts: alerts}, err
	}))
	mux.HandleFunc("GET /api/admin-summary", dashboardEndpoint(sessions, true, store.AdminSummary))
}

func dashboardEndpoint[T any](sessions *account.Sessions, adminOnly bool, read func(context.Context, time.Time) (T, error)) http.HandlerFunc {
	if sessions == nil {
		return func(w http.ResponseWriter, _ *http.Request) {
			writeAccountError(w, http.StatusServiceUnavailable, "Dashboard data is unavailable.")
		}
	}
	return withAccount(sessions, func(w http.ResponseWriter, r *http.Request, user account.User) {
		if adminOnly && user.Role != "admin" {
			writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
			return
		}
		data, err := read(r.Context(), time.Now())
		if err != nil {
			writeAccountError(w, http.StatusServiceUnavailable, "Dashboard data is unavailable.")
			return
		}
		writeAccountResponse(w, http.StatusOK, data)
	})
}
