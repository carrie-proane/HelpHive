package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
)

// The original Express backend exposed 44 API routes and 10 unprefixed aliases.
// Keep the full route contract covered even when no database is configured.
func TestOriginalRouteRegistration(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	router := NewRouter(root, nil, nil, dispatch.Runtime{})
	routes := []string{
		"POST /api/signup", "POST /api/login", "GET /api/me", "PUT /api/profile",
		"GET /api/users/example/trust", "GET /users/example/trust", "GET /api/leaderboard",
		"GET /api/admin-summary", "GET /api/review-queue", "PUT /api/needs/example", "PUT /api/needs/example/reject",
		"GET /api/coordinators/vetting-queue", "POST /api/tasks/example/vet", "GET /api/companies",
		"GET /api/companies/example/csr-stats", "GET /api/csr-report", "POST /api/companies/example/report",
		"GET /api/dispatch/spatial-index", "GET /dispatch/spatial-index",
		"GET /api/volunteers/example/notifications", "GET /volunteers/example/notifications",
		"POST /api/volunteers/example/location", "POST /volunteers/example/location",
		"GET /api/tasks/nearby", "GET /tasks/nearby",
		"POST /api/tasks/example/accept", "POST /tasks/example/accept",
		"POST /api/tasks/example/decline", "POST /tasks/example/decline",
		"POST /api/dispatch/outcomes", "POST /api/match", "GET /api/health",
		"POST /api/whatsapp", "POST /api/surveys", "POST /api/voice", "POST /api/manual-need",
		"GET /api/ngos", "POST /api/ngos", "GET /api/overview", "GET /api/issues", "GET /api/alerts",
		"POST /api/volunteers/sos", "POST /api/sos/example/resolve", "GET /api/sos/active",
		"GET /api/tasks", "POST /api/tasks", "POST /tasks",
		"POST /api/tasks/example/confirm", "POST /tasks/example/confirm",
		"PATCH /api/tasks/example/resolve", "PATCH /tasks/example/resolve",
		"POST /api/tasks/example/volunteer", "POST /api/tasks/example/complete", "POST /api/tasks/example/feedback",
		// Additional Go endpoints and durable notification transport.
		"GET /api/ready", "GET /api/csr-reports/example/download", "GET /api/report-media/example", "GET /dispatch/ws",
	}
	for _, route := range routes {
		t.Run(route, func(t *testing.T) {
			method, path, _ := strings.Cut(route, " ")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(method, path, nil))
			want := http.StatusServiceUnavailable
			if path == "/api/health" {
				want = http.StatusOK
			}
			if response.Code != want {
				t.Fatalf("status = %d, want %d: %s", response.Code, want, response.Body.String())
			}
		})
	}
}
