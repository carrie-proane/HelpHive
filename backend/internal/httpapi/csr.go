package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/csr"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

var (
	errCompanyNotLinked = errors.New("no company is linked to this account")
	errCompanyAccess    = errors.New("you do not have access to this company")
)

func registerCSRRoutes(mux *http.ServeMux, pool *sql.DB, sessions *account.Sessions) {
	store := postgres.NewCSRStore(pool)
	renderer := csr.NewPDFRenderer()
	for _, route := range []struct {
		pattern string
		handle  func(http.ResponseWriter, *http.Request, account.User)
	}{
		{"GET /api/companies", listCompanies(store)},
		{"GET /api/companies/{id}/csr-stats", csrStats(store)},
		{"GET /api/csr-report", csrStats(store)},
		{"POST /api/companies/{id}/report", generateCSRReport(store, renderer)},
		{"GET /api/csr-reports/{id}/download", downloadCSRReport(store)},
	} {
		if pool == nil || sessions == nil {
			mux.HandleFunc(route.pattern, func(w http.ResponseWriter, _ *http.Request) {
				writeAccountError(w, http.StatusServiceUnavailable, "CSR reporting is unavailable.")
			})
			continue
		}
		mux.HandleFunc(route.pattern, withCSRAccount(sessions, route.handle))
	}
}

func withCSRAccount(sessions *account.Sessions, next func(http.ResponseWriter, *http.Request, account.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		withAccount(sessions, func(w http.ResponseWriter, _ *http.Request, actor account.User) {
			if actor.Role != "admin" && actor.Role != "corporate" {
				writeAccountError(w, http.StatusForbidden, "You do not have access to this route.")
				return
			}
			// Browser PDF rendering can take longer than the account lookup.
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			defer cancel()
			next(w, r.WithContext(ctx), actor)
		})(w, r)
	}
}

func listCompanies(store postgres.CSRStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, actor account.User) {
		companies, err := store.Companies(r.Context(), actor)
		if err != nil {
			writeCSRError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, struct {
			Companies []csr.Company `json:"companies"`
		}{companies})
	}
}

func csrCompanyID(ctx context.Context, store postgres.CSRStore, actor account.User, requested string) (string, error) {
	if actor.Role == "corporate" {
		if actor.CompanyID == nil || *actor.CompanyID == "" {
			return "", errCompanyNotLinked
		}
		if requested != "" && requested != *actor.CompanyID {
			return "", errCompanyAccess
		}
		return *actor.CompanyID, nil
	}
	if requested != "" {
		return requested, nil
	}
	if actor.CompanyID != nil && *actor.CompanyID != "" {
		return *actor.CompanyID, nil
	}
	companies, err := store.Companies(ctx, actor)
	if err != nil {
		return "", err
	}
	if len(companies) == 0 {
		return "", csr.ErrCompanyNotFound
	}
	return companies[0].ID, nil
}

func csrStats(store postgres.CSRStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, actor account.User) {
		id, err := csrCompanyID(r.Context(), store, actor, r.PathValue("id"))
		if err != nil {
			writeCSRError(w, err)
			return
		}
		query := r.URL.Query()
		filters := csr.Filters{StartDate: query.Get("startDate"), EndDate: query.Get("endDate"), NGOID: query.Get("ngoId")}
		dates, err := filters.DateRange()
		if err != nil {
			writeCSRError(w, err)
			return
		}
		stats, err := store.Stats(r.Context(), id, dates)
		if err != nil {
			writeCSRError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusOK, stats)
	}
}

func generateCSRReport(store postgres.CSRStore, renderer *csr.PDFRenderer) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, actor account.User) {
		id, err := csrCompanyID(r.Context(), store, actor, r.PathValue("id"))
		if err != nil {
			writeCSRError(w, err)
			return
		}
		var filters csr.Filters
		if r.Body != http.NoBody && !readProfileInput(w, r, &filters) {
			return
		}
		dates, err := filters.DateRange()
		if err != nil {
			writeCSRError(w, err)
			return
		}
		stats, err := store.Stats(r.Context(), id, dates)
		if err != nil {
			writeCSRError(w, err)
			return
		}
		generated := time.Now().UTC()
		pdf, err := renderer.Render(r.Context(), stats, generated)
		if err != nil {
			writeCSRError(w, err)
			return
		}
		reportID := values.CreateID("report")
		path := "/api/csr-reports/" + reportID + "/download"
		if err := store.SaveReport(r.Context(), reportID, id, path, generated, pdf); err != nil {
			writeCSRError(w, err)
			return
		}
		writeAccountResponse(w, http.StatusCreated, struct {
			Path        string `json:"path"`
			DownloadURL string `json:"downloadUrl"`
			Filename    string `json:"filename"`
		}{path, path, "csr-" + reportID + ".pdf"})
	}
}

func downloadCSRReport(store postgres.CSRStore) func(http.ResponseWriter, *http.Request, account.User) {
	return func(w http.ResponseWriter, r *http.Request, actor account.User) {
		id := r.PathValue("id")
		pdf, err := store.Download(r.Context(), id, actor)
		if err != nil {
			writeCSRError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "csr-" + id + ".pdf"}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(pdf)
	}
}

func writeCSRError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, csr.ErrInvalidDates):
		writeAccountError(w, http.StatusBadRequest, "Choose a valid start and end date (YYYY-MM-DD).")
	case errors.Is(err, errCompanyNotLinked):
		writeAccountError(w, http.StatusBadRequest, "No company is linked to this account.")
	case errors.Is(err, errCompanyAccess):
		writeAccountError(w, http.StatusForbidden, "You do not have access to this company.")
	case errors.Is(err, csr.ErrCompanyNotFound):
		writeAccountError(w, http.StatusNotFound, "Company not found.")
	case errors.Is(err, csr.ErrReportNotFound):
		writeAccountError(w, http.StatusNotFound, "Report not found.")
	default:
		slog.Warn("CSR request failed", "error", err)
		writeAccountError(w, http.StatusServiceUnavailable, "CSR reporting is unavailable.")
	}
}
