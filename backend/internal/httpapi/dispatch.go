package httpapi

import (
	"cmp"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

func registerDispatchRoutes(mux *http.ServeMux, pool *sql.DB, sessions *account.Sessions, runtime dispatch.Runtime) {
	store := postgres.NewTaskStore(pool)
	config, configErr := runtime.Config, runtime.Err
	for _, route := range []struct {
		method string
		path   string
		handle func(http.ResponseWriter, *http.Request, account.User)
	}{
		{"POST", "/volunteers/{id}/location", dispatchLocation(store, config, configErr)},
		{"GET", "/tasks/nearby", nearbyDispatchTasks(store, config, configErr)},
		{"POST", "/tasks/{id}/accept", acceptDispatchTask(store)},
		{"POST", "/tasks/{id}/decline", declineDispatchTask(store)},
	} {
		handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeAccountError(w, http.StatusServiceUnavailable, "Dispatch is unavailable.")
		})
		if pool != nil && sessions != nil {
			handler = withAccount(sessions, func(w http.ResponseWriter, r *http.Request, user account.User) {
				if user.Role != "volunteer" && user.Role != "admin" {
					writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
					return
				}
				route.handle(w, r, user)
			})
		}
		mux.HandleFunc(route.method+" /api"+route.path, handler)
		mux.HandleFunc(route.method+" "+route.path, handler)
	}
	polls := &offerPoller{lookup: store.PendingDispatchOffer}
	notifications := dispatchNotifications(store, sessions, polls)
	mux.HandleFunc("GET /api/volunteers/{id}/notifications", notifications)
	mux.HandleFunc("GET /volunteers/{id}/notifications", notifications)
	if pool == nil {
		sessions = nil
	}
	socket := dispatchWebSocket(store, sessions, config, configErr, polls)
	mux.HandleFunc("GET /dispatch/ws", socket)
	if config.WebSocketPath != "/dispatch/ws" && config.WebSocketPath != "/" && strings.HasPrefix(config.WebSocketPath, "/") &&
		config.WebSocketPath != "/dispatch/spatial-index" && !strings.ContainsAny(config.WebSocketPath, "{}?# \t\r\n") {
		mux.HandleFunc("GET "+config.WebSocketPath, socket)
	}
	registerDispatchAdminRoutes(mux, pool, sessions, config, configErr)
}

func dispatchLocation(store postgres.TaskStore, config dispatch.Config, configErr error) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		var body map[string]any
		if !readTaskInput(w, r, &body) {
			return
		}
		var input dispatch.AvailabilityUpdate
		if hasReportField(body, "location", "latitude", "lat", "gps_lat", "longitude", "lng", "gps_lng") {
			coordinates, err := geo.ReadLatLngFromBody(body)
			if err != nil {
				writeAccountError(w, http.StatusBadRequest, "location.lat and location.lng must be valid coordinates.")
				return
			}
			input.Coordinates = &coordinates
		}
		switch strings.ToLower(reportText(body, "status")) {
		case "busy", "offline":
			available := false
			input.Available = &available
		case "available":
			available := true
			input.Available = &available
		default:
			input.Available = availabilityFlag(body["isAvailable"])
		}
		mode, valid := dispatchRequestedMode(body)
		if !valid {
			writeAccountError(w, http.StatusBadRequest, "Dispatch mode must be auto_assign or volunteer_choice.")
			return
		}
		radius, err := dispatchRadius(config.DefaultRadiusMeters, reportText(body, "radiusMeters", "radius_meters"))
		if err != nil {
			writeAccountError(w, http.StatusBadRequest, "Radius must be a finite positive number.")
			return
		}
		location, err := store.UpdateDispatchLocation(r.Context(), r.PathValue("id"), user, input, mode)
		if err != nil {
			writeDispatchError(w, err)
			return
		}
		var rematch []dispatchRematch
		if configErr == nil && radius > 0 && location.DispatchMode == dispatch.ModeAutoAssign && location.Status == "available" {
			rematch = []dispatchRematch{}
			offer, err := store.OfferAutomaticTask(r.Context(), location.ID, dispatch.SearchOptions{
				NearbyOptions: dispatch.NearbyOptions{RadiusMeters: radius, SpeedKMPH: config.AverageSpeedKMPH}, Config: config,
			})
			if err != nil {
				slog.Warn("Automatic dispatch offer failed", "error", err)
			} else if offer != nil {
				location.Status = "busy"
				rematch = append(rematch, dispatchRematch{
					TaskID: offer.Task.ID,
					Result: dispatchRematchResult{Assigned: true, TaskID: offer.Task.ID,
						VolunteerID: location.ID, AssignmentID: offer.ID, Score: offer.Score},
				})
			}
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Volunteer dispatch.VolunteerLocation `json:"volunteer"`
			Rematch   []dispatchRematch          `json:"rematch"`
		}{Volunteer: location, Rematch: rematch})
	}
}

type dispatchRematch struct {
	TaskID string                `json:"taskId"`
	Result dispatchRematchResult `json:"result"`
}

type dispatchRematchResult struct {
	Assigned     bool    `json:"assigned"`
	TaskID       string  `json:"taskId"`
	VolunteerID  string  `json:"volunteerId"`
	AssignmentID string  `json:"assignmentId"`
	Score        float64 `json:"score"`
}

func dispatchRequestedMode(body map[string]any) (string, bool) {
	if raw := reportText(body, "dispatchMode", "assignmentMode", "mode"); raw != "" {
		return dispatch.ParseMode(raw)
	}
	raw, exists := body["autoDispatch"]
	if !exists {
		return "", true
	}
	automatic := availabilityFlag(raw)
	if automatic == nil {
		return "", false
	}
	if *automatic {
		return dispatch.ModeAutoAssign, true
	}
	return dispatch.ModeVolunteerChoice, true
}

func dispatchRadius(fallback float64, value string) (float64, error) {
	if value == "" {
		return fallback, nil
	}
	radius, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || radius <= 0 || math.IsInf(radius, 0) || math.IsNaN(radius) {
		return 0, errors.New("radius must be a finite positive number")
	}
	return radius, nil
}

func availabilityFlag(value any) *bool {
	switch flag := value.(type) {
	case bool:
		return &flag
	case string:
		switch strings.ToLower(strings.TrimSpace(flag)) {
		case "true", "1", "yes":
			available := true
			return &available
		case "false", "0", "no":
			available := false
			return &available
		}
	}
	return nil
}

func nearbyDispatchTasks(store postgres.TaskStore, config dispatch.Config, configErr error) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		if configErr != nil {
			writeAccountError(w, http.StatusServiceUnavailable, "Nearby tasks are unavailable.")
			return
		}
		query := r.URL.Query()
		radius, err := dispatchRadius(config.DefaultRadiusMeters, cmp.Or(query.Get("radiusMeters"), query.Get("radius_meters")))
		if err != nil {
			writeAccountError(w, http.StatusBadRequest, "Radius must be a finite positive number.")
			return
		}
		if radius <= 0 {
			writeAccountError(w, http.StatusServiceUnavailable, "Nearby tasks are unavailable.")
			return
		}
		options := dispatch.SearchOptions{
			NearbyOptions: dispatch.NearbyOptions{
				RadiusMeters: radius, SpeedKMPH: config.AverageSpeedKMPH,
				SortByUrgency: strings.EqualFold(query.Get("sort"), "urgency"),
			},
			Config: config,
		}
		tasks, err := store.Nearby(r.Context(), user, strings.TrimSpace(query.Get("volunteerId")), options)
		if err != nil {
			writeDispatchError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Tasks []dispatch.NearbyTask `json:"tasks"`
		}{Tasks: tasks})
	}
}

func acceptDispatchTask(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		var body map[string]any
		if !readTaskInput(w, r, &body) {
			return
		}
		payload, assignment, err := store.AcceptDispatchTask(r.Context(), r.PathValue("id"), reportText(body, "volunteerId", "volunteer_id"), user)
		if err != nil {
			writeDispatchError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Task       task.TaskPayload    `json:"task"`
			Assignment dispatch.Assignment `json:"assignment"`
		}{Task: payload, Assignment: assignment})
	}
}

func declineDispatchTask(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		var body map[string]any
		if !readTaskInput(w, r, &body) {
			return
		}
		id := r.PathValue("id")
		volunteerID, err := store.DeclineDispatchTask(r.Context(), id, reportText(body, "volunteerId", "volunteer_id"), reportText(body, "notes"), user)
		if err != nil {
			writeDispatchError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Declined    bool      `json:"declined"`
			TaskID      string    `json:"taskId"`
			VolunteerID string    `json:"volunteerId"`
			Rematch     *struct{} `json:"rematch"`
		}{Declined: true, TaskID: id, VolunteerID: volunteerID})
	}
}

func writeDispatchError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, dispatch.ErrVolunteerNotFound):
		writeAccountError(w, http.StatusNotFound, "Volunteer not found.")
	case errors.Is(err, dispatch.ErrVolunteerAccess):
		writeAccountError(w, http.StatusForbidden, "You cannot update this volunteer location.")
	case errors.Is(err, dispatch.ErrLocationRequired):
		writeAccountError(w, http.StatusUnprocessableEntity, "A volunteer location is required.")
	case errors.Is(err, dispatch.ErrTaskTaken):
		writeAccountError(w, http.StatusConflict, "This task is already assigned.")
	case errors.Is(err, dispatch.ErrAssignmentMissing):
		writeAccountError(w, http.StatusNotFound, "Assignment not found.")
	default:
		writeTaskError(w, err)
	}
}
