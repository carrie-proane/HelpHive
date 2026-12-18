package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
)

func registerDispatchAdminRoutes(mux *http.ServeMux, pool *sql.DB, sessions *account.Sessions, config dispatch.Config, configErr error) {
	store := postgres.NewTaskStore(pool)
	for _, route := range []struct {
		pattern string
		roles   []string
		handle  func(http.ResponseWriter, *http.Request, account.User)
	}{
		{"GET /api/dispatch/spatial-index", []string{"admin"}, spatialIndex(store, config, configErr)},
		{"GET /dispatch/spatial-index", []string{"admin"}, spatialIndex(store, config, configErr)},
		{"POST /api/match", []string{"admin"}, runAdminMatching(store)},
		{"POST /api/dispatch/outcomes", []string{"admin", "ngo", "volunteer"}, recordDispatchOutcome(store)},
	} {
		if pool == nil || sessions == nil {
			mux.HandleFunc(route.pattern, func(w http.ResponseWriter, _ *http.Request) {
				writeAccountError(w, http.StatusServiceUnavailable, "Dispatch is unavailable.")
			})
			continue
		}
		mux.HandleFunc(route.pattern, withAccount(sessions, func(w http.ResponseWriter, r *http.Request, actor account.User) {
			if !slices.Contains(route.roles, actor.Role) {
				writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
				return
			}
			route.handle(w, r, actor)
		}))
	}
}

func spatialIndex(store postgres.TaskStore, config dispatch.Config, configErr error) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, _ account.User) {
		if configErr != nil {
			writeAccountError(w, http.StatusServiceUnavailable, "The dispatch spatial index is unavailable.")
			return
		}
		result, err := store.SpatialIndex(r.Context(), config.H3Resolution)
		if err != nil {
			writeAccountError(w, http.StatusServiceUnavailable, "The dispatch spatial index is unavailable.")
			return
		}
		writeAccountResponse(w, http.StatusOK, result)
	}
}

func runAdminMatching(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, _ account.User) {
		matches, err := store.RunAdminMatching(r.Context())
		if err != nil {
			writeDispatchError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Matches []postgres.AdminMatch `json:"matches"`
		}{Matches: matches})
	}
}

func recordDispatchOutcome(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, actor account.User) {
		var body map[string]any
		if !readTaskInput(w, r, &body) {
			return
		}
		input := postgres.OutcomeInput{
			TaskID:       reportText(body, "taskId", "task_id"),
			VolunteerID:  reportText(body, "volunteerId", "volunteer_id"),
			AssignmentID: reportText(body, "assignmentId", "assignment_id"),
			Outcome:      reportText(body, "outcome"),
			Notes:        reportText(body, "notes"),
		}
		if input.TaskID == "" {
			writeAccountError(w, http.StatusBadRequest, "Task ID is required.")
			return
		}
		switch correction := body["correction"].(type) {
		case map[string]any, []any:
			raw, err := json.Marshal(correction)
			if err != nil {
				writeAccountError(w, http.StatusBadRequest, "Invalid outcome correction.")
				return
			}
			input.Correction = raw
		}
		outcome, created, err := store.RecordDispatchOutcome(r.Context(), actor, input)
		if err != nil {
			writeOutcomeError(w, err)
			return
		}
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		writeAccountResponse(w, status, struct {
			Outcome postgres.DispatchOutcome `json:"outcome"`
		}{Outcome: outcome})
	}
}

func writeOutcomeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, postgres.ErrInvalidOutcome):
		writeAccountError(w, http.StatusBadRequest, "Outcome must be completed, cancelled, false, declined, or accepted.")
	case errors.Is(err, postgres.ErrOutcomeAccess):
		writeAccountError(w, http.StatusForbidden, "You cannot record this dispatch outcome.")
	case errors.Is(err, postgres.ErrOutcomeMismatch):
		writeAccountError(w, http.StatusBadRequest, "The assignment must belong to the specified task and volunteer.")
	case errors.Is(err, postgres.ErrOutcomeTransition):
		writeAccountError(w, http.StatusConflict, "This outcome conflicts with the current task or assignment status.")
	default:
		writeDispatchError(w, err)
	}
}
