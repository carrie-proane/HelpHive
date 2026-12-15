package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"mime"
	"net/http"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

func registerTaskRoutes(mux *http.ServeMux, pool *sql.DB, sessions *account.Sessions) {
	store := postgres.NewTaskStore(pool)
	for _, route := range []struct {
		pattern string
		handle  func(http.ResponseWriter, *http.Request, account.User)
	}{
		{"GET /api/tasks", listTasks(store)},
		{"POST /api/tasks", createReportedTask(store)},
		{"POST /tasks", createReportedTask(store)},
		{"POST /api/tasks/{id}/confirm", confirmReportedTask(store)},
		{"POST /tasks/{id}/confirm", confirmReportedTask(store)},
		{"PATCH /api/tasks/{id}/resolve", resolveReportedTask(store)},
		{"PATCH /tasks/{id}/resolve", resolveReportedTask(store)},
		{"POST /api/tasks/{id}/volunteer", volunteerForTask(store)},
		{"POST /api/tasks/{id}/complete", completeTask(store)},
		{"POST /api/tasks/{id}/feedback", taskFeedback(store)},
	} {
		if pool == nil || sessions == nil {
			mux.HandleFunc(route.pattern, func(w http.ResponseWriter, _ *http.Request) {
				writeAccountError(w, http.StatusServiceUnavailable, "Tasks are unavailable.")
			})
			continue
		}
		mux.HandleFunc(route.pattern, withAccount(sessions, route.handle))
	}
}

func listTasks(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		items, err := store.List(r.Context(), user)
		if err != nil {
			writeTaskError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Tasks []task.TaskPayload `json:"tasks"`
		}{Tasks: items})
	}
}

func volunteerForTask(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		if user.Role != "volunteer" && user.Role != "admin" {
			writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
			return
		}
		payload, err := store.Volunteer(r.Context(), r.PathValue("id"), user)
		writeTaskResult(w, payload, err)
	}
}

func completeTask(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		var input struct {
			Notes string `json:"notes"`
		}
		if !readTaskInput(w, r, &input) {
			return
		}
		payload, err := store.Complete(r.Context(), r.PathValue("id"), user, input.Notes)
		writeTaskResult(w, payload, err)
	}
}

func taskFeedback(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		if user.Role != "volunteer" && user.Role != "admin" && user.Role != "ngo" {
			writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
			return
		}
		var body struct {
			Rating   json.Number     `json:"rating"`
			Verified json.RawMessage `json:"verified"`
			Comments string          `json:"comments"`
		}
		if !readTaskInput(w, r, &body) {
			return
		}
		input := task.FeedbackInput{Rating: 3, Verified: true, Comments: strings.TrimSpace(body.Comments)}
		if body.Rating != "" {
			rating, err := body.Rating.Float64()
			if err != nil || math.IsInf(rating, 0) || math.IsNaN(rating) {
				writeAccountError(w, http.StatusBadRequest, "Rating must be a number.")
				return
			}
			if rating != 0 {
				input.Rating = int(math.Round(min(5, max(1, rating))))
			}
		}
		switch string(body.Verified) {
		case "", "null", "true", `"true"`:
		case "false", `"false"`:
			input.Verified = false
		default:
			writeAccountError(w, http.StatusBadRequest, "Verified must be a boolean.")
			return
		}
		feedback, err := store.SubmitFeedback(r.Context(), r.PathValue("id"), user, input)
		if err != nil {
			writeTaskError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Feedback task.Feedback `json:"feedback"`
			Message  string        `json:"message"`
		}{Feedback: feedback, Message: "Thank you for your feedback."})
	}
}

func readTaskInput(w http.ResponseWriter, r *http.Request, input any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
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
		writeAccountError(w, http.StatusBadRequest, "Invalid task request.")
	default:
		return true
	}
	return false
}

func writeTaskResult(w http.ResponseWriter, payload task.TaskPayload, err error) {
	if err != nil {
		writeTaskError(w, err)
		return
	}
	writeAccountResponse(w, http.StatusOK, struct {
		Task task.TaskPayload `json:"task"`
	}{Task: payload})
}

func writeTaskError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, task.ErrTaskNotFound):
		writeAccountError(w, http.StatusNotFound, "Task not found.")
	case errors.Is(err, task.ErrNotOpen):
		writeAccountError(w, http.StatusBadRequest, "This task is not available for volunteering.")
	case errors.Is(err, task.ErrNotCompletable):
		writeAccountError(w, http.StatusBadRequest, "This task is not available for completion.")
	case errors.Is(err, task.ErrCannotComplete):
		writeAccountError(w, http.StatusForbidden, "You cannot complete this task.")
	case errors.Is(err, task.ErrFeedbackExists):
		writeAccountError(w, http.StatusConflict, "Feedback has already been submitted for this task.")
	default:
		writeAccountError(w, http.StatusServiceUnavailable, "Tasks are unavailable.")
	}
}
