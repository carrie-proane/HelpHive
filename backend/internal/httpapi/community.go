package httpapi

import (
	"errors"
	"net/http"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
)

func leaderboard(sessions *account.Sessions) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, _ account.User) {
		entries, err := sessions.Leaderboard(r.Context())
		if err != nil {
			writeAccountError(w, http.StatusServiceUnavailable, "Leaderboard is unavailable.")
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Leaderboard []account.LeaderboardEntry `json:"leaderboard"`
		}{Leaderboard: entries})
	}
}

func userTrust(sessions *account.Sessions) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		metrics, err := sessions.Trust(r.Context(), user, r.PathValue("id"))
		switch {
		case errors.Is(err, account.ErrForbidden):
			writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
		case errors.Is(err, account.ErrNotFound):
			writeAccountError(w, http.StatusNotFound, "User not found.")
		case err != nil:
			writeAccountError(w, http.StatusServiceUnavailable, "Trust lookup is unavailable.")
		default:
			writeAccountResponse(w, http.StatusOK, metrics)
		}
	}
}
