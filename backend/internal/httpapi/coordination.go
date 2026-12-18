package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
)

func registerCoordinationRoutes(mux *http.ServeMux, pool *sql.DB, sessions *account.Sessions) {
	organizations := postgres.NewAccountStore(pool)
	sos := postgres.NewSOSStore(pool)
	for _, route := range []struct {
		pattern string
		roles   []string
		handle  func(http.ResponseWriter, *http.Request, account.User)
	}{
		{"GET /api/ngos", nil, listNGOs(organizations)},
		{"POST /api/ngos", []string{"corporate", "admin"}, registerNGO(sessions)},
		{"POST /api/volunteers/sos", []string{"volunteer"}, raiseSOS(sos)},
		{"GET /api/sos/active", []string{"admin", "ngo"}, activeSOS(sos)},
		{"POST /api/sos/{id}/resolve", []string{"admin", "ngo"}, resolveSOS(sos)},
	} {
		if pool == nil || sessions == nil {
			mux.HandleFunc(route.pattern, func(w http.ResponseWriter, _ *http.Request) {
				writeAccountError(w, http.StatusServiceUnavailable, "Coordination services are unavailable.")
			})
			continue
		}
		mux.HandleFunc(route.pattern, withAccount(sessions, func(w http.ResponseWriter, r *http.Request, user account.User) {
			if len(route.roles) > 0 && !slices.Contains(route.roles, user.Role) {
				writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
				return
			}
			route.handle(w, r, user)
		}))
	}
}

func listNGOs(store postgres.AccountStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		ngos, err := store.ListNGOs(r.Context(), user)
		if err != nil {
			writeAccountError(w, http.StatusServiceUnavailable, "NGO records are unavailable.")
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			NGOs []account.NGOStats `json:"ngos"`
		}{NGOs: ngos})
	}
}

func registerNGO(sessions *account.Sessions) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, _ account.User) {
		var input account.NGORegistration
		if !readProfileInput(w, r, &input) {
			return
		}
		ngo, err := sessions.RegisterNGO(r.Context(), input)
		if err != nil {
			writeProfileError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusCreated, struct {
			NGO account.NGO `json:"ngo"`
		}{NGO: ngo})
	}
}

func raiseSOS(store postgres.SOSStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		var input map[string]any
		if !readProfileInput(w, r, &input) {
			return
		}
		latitude, latErr := reportCoordinate(input["latitude"])
		longitude, lngErr := reportCoordinate(input["longitude"])
		coords := geo.Coordinates{}
		if latitude != nil {
			coords.Latitude = *latitude
		}
		if longitude != nil {
			coords.Longitude = *longitude
		}
		if latErr != nil || lngErr != nil || geo.ValidateCoordinates(coords, "location") != nil {
			writeAccountError(w, http.StatusBadRequest, "Latitude and longitude must be valid coordinates when supplied.")
			return
		}
		alert, created, err := store.Raise(r.Context(), user.ID, latitude, longitude)
		if err != nil {
			writeSOSError(w, err)
			return
		}
		status, message := http.StatusOK, "Your SOS alert is already active."
		if created {
			status, message = http.StatusCreated, "SOS recorded. Coordinators can see the alert."
		}
		writeSOSResponse(w, status, alert, message)
	}
}

func activeSOS(store postgres.SOSStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, _ account.User) {
		alerts, err := store.Active(r.Context())
		if err != nil {
			writeSOSError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Alerts []postgres.SOSAlert `json:"alerts"`
		}{Alerts: alerts})
	}
}

func resolveSOS(store postgres.SOSStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, _ account.User) {
		alert, err := store.Resolve(r.Context(), r.PathValue("id"))
		if err != nil {
			writeSOSError(w, err)
			return
		}
		writeSOSResponse(w, http.StatusOK, alert, "SOS alert resolved.")
	}
}

func writeSOSResponse(w http.ResponseWriter, status int, alert postgres.SOSAlert, message string) {
	writeAccountResponse(w, status, struct {
		Alert   postgres.SOSAlert `json:"alert"`
		Message string            `json:"message"`
	}{Alert: alert, Message: message})
}

func writeSOSError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, postgres.ErrSOSProfileMissing):
		writeAccountError(w, http.StatusNotFound, "Volunteer profile not found.")
	case errors.Is(err, postgres.ErrSOSNotFound):
		writeAccountError(w, http.StatusNotFound, "SOS alert not found.")
	case errors.Is(err, postgres.ErrSOSResolved):
		writeAccountError(w, http.StatusBadRequest, "This alert has already been resolved.")
	default:
		writeAccountError(w, http.StatusServiceUnavailable, "SOS alerts are unavailable.")
	}
}
