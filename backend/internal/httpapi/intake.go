package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

func registerIntakeRoutes(mux *http.ServeMux, pool *sql.DB, sessions *account.Sessions) {
	store := postgres.NewIntakeStore(pool)
	for _, route := range []struct {
		pattern   string
		adminOnly bool
		handle    func(http.ResponseWriter, *http.Request, account.User)
	}{
		{"POST /api/manual-need", false, manualNeed(store)},
		{"GET /api/review-queue", true, reviewQueue(store)},
		{"PUT /api/needs/{id}", true, resolveReview(store, true)},
		{"PUT /api/needs/{id}/reject", true, resolveReview(store, false)},
		{"GET /api/coordinators/vetting-queue", false, vettingQueue(store)},
		{"POST /api/tasks/{id}/vet", false, vetTask(store)},
	} {
		if pool == nil || sessions == nil {
			mux.HandleFunc(route.pattern, func(w http.ResponseWriter, _ *http.Request) {
				writeAccountError(w, http.StatusServiceUnavailable, "Report intake is unavailable.")
			})
			continue
		}
		mux.HandleFunc(route.pattern, withAccount(sessions, func(w http.ResponseWriter, r *http.Request, user account.User) {
			if user.Role != "admin" && (route.adminOnly || user.Role != "ngo") {
				writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
				return
			}
			route.handle(w, r, user)
		}))
	}
	registerMediaIntakeRoutes(mux, pool, sessions)
	registerWhatsAppRoute(mux, pool)
}

func manualNeed(store postgres.IntakeStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		var input struct {
			Description string `json:"description"`
		}
		if !readIntakeInput(w, r, &input) {
			return
		}
		need, err := store.CreateManualNeed(r.Context(), user.ID, input.Description)
		if err != nil {
			writeIntakeError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusCreated, struct {
			Need task.Need `json:"need"`
		}{Need: need})
	}
}

func reviewQueue(store postgres.IntakeStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, _ account.User) {
		items, err := store.ReviewQueue(r.Context())
		if err != nil {
			writeIntakeError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Items []task.ReviewItem `json:"items"`
		}{Items: items})
	}
}

func resolveReview(store postgres.IntakeStore, approved bool) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, _ account.User) {
		var correction *task.ReviewCorrection
		if approved {
			correction = new(task.ReviewCorrection)
			if !readIntakeInput(w, r, correction) {
				return
			}
		}
		changedAt, err := store.ResolveReview(r.Context(), r.PathValue("id"), correction)
		if err != nil {
			writeIntakeError(w, err)
			return
		}
		response := struct {
			OK         bool       `json:"ok"`
			RejectedAt *time.Time `json:"rejectedAt,omitempty"`
		}{OK: true}
		if !approved {
			response.RejectedAt = &changedAt
		}
		writeAccountResponse(w, http.StatusOK, response)
	}
}

func vettingQueue(store postgres.IntakeStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, _ account.User) {
		items, err := store.VettingQueue(r.Context())
		if err != nil {
			writeIntakeError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Items []task.VettingItem `json:"items"`
		}{Items: items})
	}
}

func vetTask(store postgres.IntakeStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, _ account.User) {
		var input struct {
			Approved json.RawMessage `json:"approved"`
		}
		if !readIntakeInput(w, r, &input) {
			return
		}
		var approved bool
		switch string(input.Approved) {
		case "", "null", "true", `"true"`:
			approved = true
		case "false", `"false"`:
		default:
			writeAccountError(w, http.StatusBadRequest, "Approved must be a boolean.")
			return
		}
		vetted, err := store.VetTask(r.Context(), r.PathValue("id"), approved)
		if err != nil {
			writeIntakeError(w, err)
			return
		}
		message := "Task rejected."
		if approved {
			message = "Task approved."
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Task    task.VettedTask `json:"task"`
			Message string          `json:"message"`
		}{Task: vetted, Message: message})
	}
}

func readIntakeInput(w http.ResponseWriter, r *http.Request, input any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var err error
	if mediaType == "application/x-www-form-urlencoded" {
		err = decodeProfileForm(r, input)
	} else {
		err = decodeAccountJSON(r, input)
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeAccountError(w, http.StatusRequestEntityTooLarge, "The request is too large.")
	case err != nil:
		writeAccountError(w, http.StatusBadRequest, "Invalid report request.")
	default:
		return true
	}
	return false
}

func writeIntakeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, task.ErrDescriptionRequired):
		writeAccountError(w, http.StatusBadRequest, "Please describe the need.")
	case errors.Is(err, task.ErrCorrectionTooLong):
		writeAccountError(w, http.StatusBadRequest, "Title and location must be at most 255 characters.")
	case errors.Is(err, task.ErrReviewNotFound):
		writeAccountError(w, http.StatusNotFound, "Review item not found.")
	case errors.Is(err, task.ErrReviewProcessed):
		writeAccountError(w, http.StatusBadRequest, "This review item has already been processed.")
	case errors.Is(err, task.ErrTaskNotFound):
		writeAccountError(w, http.StatusNotFound, "Task not found.")
	case errors.Is(err, task.ErrTaskNotPending):
		writeAccountError(w, http.StatusBadRequest, "This task is not awaiting vetting.")
	default:
		writeAccountError(w, http.StatusServiceUnavailable, "Report intake is unavailable.")
	}
}
