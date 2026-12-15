package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
)

func signup(sessions *account.Sessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input account.SignupInput
		if !readProfileInput(w, r, &input) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		session, err := sessions.SignUp(ctx, input)
		if err != nil {
			writeProfileError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusCreated, session)
	}
}

func updateProfile(sessions *account.Sessions) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, user account.User) {
		var input account.ProfileUpdate
		if !readProfileInput(w, r, &input) {
			return
		}
		updated, err := sessions.UpdateProfile(r.Context(), user.ID, input)
		if err != nil {
			writeProfileError(w, err)
			return
		}
		writeAccountUser(w, updated)
	}
}

func readProfileInput(w http.ResponseWriter, r *http.Request, input any) bool {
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
		writeAccountError(w, http.StatusBadRequest, "Invalid account request.")
	default:
		return true
	}
	return false
}

func decodeProfileForm(r *http.Request, input any) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	fields := make(map[string]any, len(r.PostForm))
	for key, list := range r.PostForm {
		name, array := strings.CutSuffix(key, "[]")
		if array || len(list) > 1 {
			fields[name] = list
		} else if len(list) == 1 {
			fields[name] = list[0]
		}
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, input)
}

func writeProfileError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, account.ErrInvalidRole):
		writeAccountError(w, http.StatusBadRequest, "Choose a valid role.")
	case errors.Is(err, account.ErrMissingFields):
		writeAccountError(w, http.StatusBadRequest, "Name, email, and password are required.")
	case errors.Is(err, account.ErrPasswordLength):
		writeAccountError(w, http.StatusBadRequest, "Password must be at most 72 bytes.")
	case errors.Is(err, account.ErrFieldLength):
		writeAccountError(w, http.StatusBadRequest, "A profile field exceeds 255 characters.")
	case errors.Is(err, account.ErrEmailTaken):
		writeAccountError(w, http.StatusConflict, "An account with that email already exists.")
	case errors.Is(err, account.ErrCompanyTaken):
		writeAccountError(w, http.StatusConflict, "A company with that name already exists.")
	case errors.Is(err, account.ErrNotFound):
		writeAccountError(w, http.StatusUnauthorized, "Authentication required.")
	default:
		writeAccountError(w, http.StatusServiceUnavailable, "The account service is unavailable.")
	}
}
