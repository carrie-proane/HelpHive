package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

func createReportedTask(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		var body map[string]any
		if !readTaskInput(w, r, &body) {
			return
		}
		fields := task.ReportFields{
			Title: reportText(body, "title"), Description: reportText(body, "description", "notes"),
			Kind: reportText(body, "type"), Severity: reportText(body, "severity", "urgency"),
			LocationName: reportText(body, "location_name", "locationName"), Category: reportText(body, "category"),
			RequiredSkills:    reportList(body, "required_skills", "requiredSkills"),
			RequiredLanguages: reportList(body, "required_languages", "requiredLanguages"),
			Source:            reportText(body, "source"),
		}
		var payload task.TaskPayload
		var err error
		if hasReportField(body, "gps_lat", "gps_lng", "device_timestamp", "media_url") ||
			!hasReportField(body, "location", "latitude", "longitude", "lat", "lng") {
			payload, err = submitVerifiedReport(r, store, user, fields, body)
		} else {
			payload, err = submitPinnedTask(r, store, user, fields, body)
		}
		if err != nil {
			writeVerificationError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusCreated, struct {
			Task     task.TaskPayload `json:"task"`
			Dispatch *struct{}        `json:"dispatch"`
		}{Task: payload})
	}
}

func submitVerifiedReport(r *http.Request, store postgres.TaskStore, user account.User, fields task.ReportFields, body map[string]any) (task.TaskPayload, error) {
	coordinates, err := confirmationGPS(body)
	if err != nil {
		return task.TaskPayload{}, err
	}
	timestamp := reportText(body, "device_timestamp")
	fields.Coordinates, err = coordinates.VerifiedPosition(timestamp)
	if err != nil {
		return task.TaskPayload{}, err
	}
	media := reportText(body, "media_url")
	report, err := task.NewVerifiedReport(fields, media)
	if err != nil {
		return task.TaskPayload{}, err
	}
	return store.SubmitVerifiedReport(r.Context(), report, task.ReportFingerprint(user.ID, fields.Coordinates, timestamp, media), user)
}

func submitPinnedTask(r *http.Request, store postgres.TaskStore, user account.User, fields task.ReportFields, body map[string]any) (task.TaskPayload, error) {
	coordinates, err := geo.ReadLatLngFromBody(body)
	if err != nil {
		return task.TaskPayload{}, errInvalidPinnedGPS
	}
	fields.Coordinates = coordinates
	var reportedAt *time.Time
	if text := reportText(body, "createdAt"); text != "" {
		stamp, err := parseReportTime(text)
		if err != nil {
			return task.TaskPayload{}, errInvalidReportTime
		}
		reportedAt = &stamp
	}
	report, err := task.NewPinnedReport(fields, reportedAt)
	if err != nil {
		return task.TaskPayload{}, err
	}
	return store.CreatePinnedTask(r.Context(), report, user)
}

func confirmReportedTask(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		var body map[string]any
		if !readTaskInput(w, r, &body) {
			return
		}
		coords, err := confirmationGPS(body)
		if err != nil {
			writeVerificationError(w, err)
			return
		}
		payload, err := store.ConfirmReport(r.Context(), r.PathValue("id"), user, coords)
		if err != nil {
			writeVerificationError(w, err)
			return
		}
		writeTaskResult(w, payload, nil)
	}
}

func resolveReportedTask(store postgres.TaskStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		if user.Role != "admin" && user.Role != "ngo" {
			writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
			return
		}
		var body struct {
			Valid *bool `json:"valid"`
		}
		if !readTaskInput(w, r, &body) {
			return
		}
		if body.Valid == nil {
			writeAccountError(w, http.StatusBadRequest, "Valid must be a boolean.")
			return
		}
		payload, count, err := store.ResolveVerification(r.Context(), r.PathValue("id"), user, *body.Valid)
		if err != nil {
			writeVerificationError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Task          task.TaskPayload `json:"task"`
			ReporterCount int              `json:"reporterCount"`
		}{Task: payload, ReporterCount: count})
	}
}

var (
	errInvalidPinnedGPS  = errors.New("location.lat and location.lng must be valid coordinates")
	errInvalidReportTime = errors.New("createdAt must be a valid timestamp")
)

func confirmationGPS(body map[string]any) (task.ConfirmationCoordinates, error) {
	latitude, err := reportCoordinate(body["gps_lat"])
	if err != nil {
		return task.ConfirmationCoordinates{}, err
	}
	longitude, err := reportCoordinate(body["gps_lng"])
	if err != nil {
		return task.ConfirmationCoordinates{}, err
	}
	coords := task.ConfirmationCoordinates{Latitude: latitude, Longitude: longitude}
	return coords, coords.Validate()
}

func reportCoordinate(value any) (*float64, error) {
	switch input := value.(type) {
	case nil:
		return nil, nil
	case float64:
		return &input, nil
	case string:
		coordinate, err := strconv.ParseFloat(strings.TrimSpace(input), 64)
		if err == nil {
			return &coordinate, nil
		}
	}
	return nil, task.ErrInvalidReportGPS
}

func hasReportField(body map[string]any, names ...string) bool {
	for _, name := range names {
		if _, found := body[name]; found {
			return true
		}
	}
	return false
}

func reportText(body map[string]any, names ...string) string {
	for _, name := range names {
		switch field := body[name].(type) {
		case string:
			if text := strings.TrimSpace(field); text != "" {
				return text
			}
		case float64:
			raw, _ := json.Marshal(field)
			return string(raw)
		}
	}
	return ""
}

func reportList(body map[string]any, names ...string) []string {
	for _, name := range names {
		switch field := body[name].(type) {
		case string:
			return values.SplitList(field)
		case []any:
			list := make([]string, 0, len(field))
			for _, item := range field {
				if text, ok := item.(string); ok {
					list = append(list, text)
				}
			}
			return values.NormalizeList(list)
		}
	}
	return nil
}

func parseReportTime(text string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", time.DateOnly} {
		if stamp, err := time.Parse(layout, text); err == nil {
			return stamp, nil
		}
	}
	return time.Time{}, errInvalidReportTime
}

func writeVerificationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, task.ErrMissingReportGPS):
		writeAccountError(w, http.StatusBadRequest, "gps_lat, gps_lng, and device_timestamp are required.")
	case errors.Is(err, task.ErrInvalidReportGPS):
		writeAccountError(w, http.StatusBadRequest, "gps_lat and gps_lng must be valid coordinates.")
	case errors.Is(err, errInvalidPinnedGPS):
		writeAccountError(w, http.StatusBadRequest, "location.lat and location.lng must be valid coordinates.")
	case errors.Is(err, errInvalidReportTime):
		writeAccountError(w, http.StatusBadRequest, "createdAt must be a valid timestamp.")
	case errors.Is(err, task.ErrReportFieldSize):
		writeAccountError(w, http.StatusBadRequest, "Title, location, source and category must be at most 255 characters.")
	case errors.Is(err, task.ErrAlreadyConfirmed):
		writeAccountError(w, http.StatusConflict, "You have already confirmed this task.")
	case errors.Is(err, task.ErrNotVerifiable):
		writeAccountError(w, http.StatusBadRequest, "This task is not awaiting verification.")
	case errors.Is(err, task.ErrVerificationResolved):
		writeAccountError(w, http.StatusConflict, "This task already has a verification decision.")
	default:
		writeTaskError(w, err)
	}
}
