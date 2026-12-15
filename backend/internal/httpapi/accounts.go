package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
)

func registerAccountRoutes(mux *http.ServeMux, sessions *account.Sessions) {
	if sessions == nil {
		unavailable := func(w http.ResponseWriter, _ *http.Request) {
			writeAccountError(w, http.StatusServiceUnavailable, "The account service is unavailable.")
		}
		for _, pattern := range []string{
			"POST /api/login", "GET /api/me", "POST /api/signup", "PUT /api/profile",
			"GET /api/leaderboard", "GET /api/users/{id}/trust", "GET /users/{id}/trust",
		} {
			mux.HandleFunc(pattern, unavailable)
		}
		return
	}
	mux.HandleFunc("POST /api/login", login(sessions))
	mux.HandleFunc("GET /api/me", withAccount(sessions, func(w http.ResponseWriter, _ *http.Request, user account.User) {
		writeAccountUser(w, user)
	}))
	mux.HandleFunc("POST /api/signup", signup(sessions))
	mux.HandleFunc("PUT /api/profile", withAccount(sessions, updateProfile(sessions)))
	mux.HandleFunc("GET /api/leaderboard", withAccount(sessions, leaderboard(sessions)))
	trust := withAccount(sessions, userTrust(sessions))
	mux.HandleFunc("GET /api/users/{id}/trust", trust)
	mux.HandleFunc("GET /users/{id}/trust", trust)
}

func login(sessions *account.Sessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		credentials, err := readCredentials(w, r)
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeAccountError(w, http.StatusRequestEntityTooLarge, "Sign-in request is too large.")
			} else {
				writeAccountError(w, http.StatusBadRequest, "Invalid sign-in request.")
			}
			return
		}
		if strings.TrimSpace(credentials.Email) == "" || credentials.Password == "" {
			writeAccountError(w, http.StatusBadRequest, "Email and password are required.")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		session, err := sessions.SignIn(ctx, credentials.Email, credentials.Password)
		switch {
		case errors.Is(err, account.ErrInvalidCredentials):
			writeAccountError(w, http.StatusUnauthorized, "Invalid email or password.")
		case err != nil:
			writeAccountError(w, http.StatusServiceUnavailable, "Sign-in is unavailable.")
		default:
			writeAccountResponse(w, http.StatusOK, session)
		}
	}
}

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func readCredentials(w http.ResponseWriter, r *http.Request) (credentials, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "application/x-www-form-urlencoded" {
		if err := r.ParseForm(); err != nil {
			return credentials{}, err
		}
		return credentials{Email: r.PostForm.Get("email"), Password: r.PostForm.Get("password")}, nil
	}

	var input credentials
	err := decodeAccountJSON(r, &input)
	return input, err
}

func decodeAccountJSON(r *http.Request, input any) error {
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(input); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("expected a single JSON body")
		}
		return err
	}
	return nil
}

func withAccount(sessions *account.Sessions, next func(http.ResponseWriter, *http.Request, account.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") || token == "" {
			writeAccountError(w, http.StatusUnauthorized, "Authentication required.")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		user, err := sessions.CurrentUser(ctx, token)
		switch {
		case errors.Is(err, account.ErrUnauthorized):
			writeAccountError(w, http.StatusUnauthorized, "Authentication required.")
		case err != nil:
			writeAccountError(w, http.StatusServiceUnavailable, "Account lookup is unavailable.")
		default:
			next(w, r.WithContext(ctx), user)
		}
	}
}

func writeAccountUser(w http.ResponseWriter, user account.User) {
	writeAccountResponse(w, http.StatusOK, struct {
		User account.User `json:"user"`
	}{User: user})
}

func writeAccountError(w http.ResponseWriter, status int, message string) {
	writeAccountResponse(w, status, map[string]string{"error": message})
}

func writeAccountResponse(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
