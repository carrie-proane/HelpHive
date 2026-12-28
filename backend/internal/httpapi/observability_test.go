package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
)

func TestRequestMetrics(t *testing.T) {
	var m Metrics
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	mux.HandleFunc("GET /stream", func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error(err)
		}
	})
	handler := m.Observe(mux)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Go(func() {
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, httptest.NewRequest("GET", "/api/tasks/private-id?token=secret", nil))
			if res.Code != 403 || res.Header().Get("X-Request-ID") == "" {
				t.Error("lost status or request ID")
			}
		})
	}
	wg.Wait()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/stream", nil))
	if !rec.Flushed {
		t.Fatal("event stream was buffered")
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != 404 {
		t.Fatal("public metrics route exposed")
	}
	rec = httptest.NewRecorder()
	m.Handler(nil, dispatch.Runtime{}).ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	for _, metric := range []string{
		`helphive_http_requests_total{route="GET /api/tasks/{id}",status="403"} 12`,
		`helphive_http_request_duration_seconds_bucket{route="GET /api/tasks/{id}",le="+Inf"} 12`,
		`helphive_http_requests_total{route="GET /stream",status="200"} 1`,
		"helphive_http_in_flight 0",
	} {
		if !strings.Contains(body, metric) {
			t.Errorf("missing %s", metric)
		}
	}
	if strings.Contains(body, "private-id") || strings.Contains(body, "secret") {
		t.Error("metrics contain request data")
	}
}

func TestHealthAndReadinessWithoutDatabase(t *testing.T) {
	for _, tc := range []struct {
		handler http.HandlerFunc
		status  int
		want    string
	}{
		{Health, 200, `"ok":true`}, {Ready(nil), 503, `"schemaReady":false`},
	} {
		w := httptest.NewRecorder()
		tc.handler(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatalf("response %d %s", w.Code, w.Body)
		}
	}
}

func TestRequestMetricsOnPanic(t *testing.T) {
	var m Metrics
	handler := m.Observe(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("test panic") }))
	func() {
		defer func() {
			if recover() != "test panic" {
				t.Fatal("middleware swallowed panic")
			}
		}()
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	}()
	if m.active.Load() != 0 || m.routes["unmatched"].statuses[500] != 1 {
		t.Fatal("aborted request metrics incorrect")
	}
}

func BenchmarkObservedHealth(b *testing.B) {
	var m Metrics
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", Health)
	observed := m.Observe(mux)
	for _, tc := range []struct {
		name    string
		handler http.Handler
	}{{"plain", mux}, {"observed", observed}} {
		b.Run(tc.name, func(b *testing.B) {
			r := httptest.NewRequest("GET", "/api/health", nil)
			for b.Loop() {
				tc.handler.ServeHTTP(httptest.NewRecorder(), r)
			}
		})
	}
}
