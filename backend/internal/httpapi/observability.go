package httpapi

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
)

var latencyBounds = [...]float64{.005, .025, .1, .25, .5, 1, 2.5, 5, 15, 60}

type routeStats struct {
	statuses map[int]uint64
	buckets  [len(latencyBounds)]uint64
	count    uint64
	seconds  float64
}

// Metrics is scoped to one server. Only registered patterns become labels.
type Metrics struct {
	active atomic.Int64
	mu     sync.Mutex
	routes map[string]*routeStats
}

type observedWriter struct {
	http.ResponseWriter
	status int
}

// Unwrap lets ResponseController and WebSocket upgrades reach the original writer.
func (w *observedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *observedWriter) WriteHeader(status int) {
	if w.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *observedWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

// Preserve sendfile for large static files and protected report downloads.
func (w *observedWriter) ReadFrom(src io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return io.Copy(w.ResponseWriter, src)
}

func (m *Metrics) Observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		m.active.Add(1)
		id := rand.Text()
		w.Header().Set("X-Request-ID", id)
		writer := &observedWriter{ResponseWriter: w}
		finished := false
		defer func() {
			m.active.Add(-1)
			status := writer.status
			if !finished {
				status = 500
			} else if status == 0 {
				status = 200
			}
			elapsed := time.Since(start)
			route := r.Pattern
			if route == "" {
				route = "unmatched"
			}
			m.record(route, status, elapsed.Seconds())
			if status < 400 && (route == "GET /api/health" || route == "GET /api/ready" || route == "GET /") {
				return
			}
			level := slog.LevelInfo
			if status >= 500 {
				level = slog.LevelError
			} else if status >= 400 {
				level = slog.LevelWarn
			}
			slog.Log(r.Context(), level, "http_request", "request_id", id, "route", route, "status", status, "duration_ms", elapsed.Milliseconds())
		}()
		next.ServeHTTP(writer, r)
		finished = true
	})
}

func (m *Metrics) record(route string, status int, seconds float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.routes == nil {
		m.routes = make(map[string]*routeStats)
	}
	stats := m.routes[route]
	if stats == nil {
		stats = &routeStats{statuses: make(map[int]uint64)}
		m.routes[route] = stats
	}
	stats.statuses[status]++
	stats.count++
	stats.seconds += seconds
	for i, bound := range latencyBounds {
		if seconds <= bound {
			stats.buckets[i]++
		}
	}
}

// Handler serves Prometheus text on a separate listener. Copy under lock so a
// slow scrape never holds up application requests.
func (m *Metrics) Handler(pool *sql.DB, runtime dispatch.Runtime) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, "# TYPE helphive_http_in_flight gauge\nhelphive_http_in_flight %d\n", m.active.Load())
		m.mu.Lock()
		snapshot := make(map[string]routeStats, len(m.routes))
		for route, stats := range m.routes {
			copyStats := *stats
			copyStats.statuses = maps.Clone(stats.statuses)
			snapshot[route] = copyStats
		}
		m.mu.Unlock()
		fmt.Fprintln(w, "# TYPE helphive_http_requests_total counter")
		for route, stats := range snapshot {
			for status, count := range stats.statuses {
				fmt.Fprintf(w, "helphive_http_requests_total{route=%q,status=\"%d\"} %d\n", route, status, count)
			}
		}
		fmt.Fprintln(w, "# TYPE helphive_http_request_duration_seconds histogram")
		for route, stats := range snapshot {
			for i, bound := range latencyBounds {
				fmt.Fprintf(w, "helphive_http_request_duration_seconds_bucket{route=%q,le=\"%g\"} %d\n", route, bound, stats.buckets[i])
			}
			fmt.Fprintf(w, "helphive_http_request_duration_seconds_bucket{route=%q,le=\"+Inf\"} %d\n", route, stats.count)
			fmt.Fprintf(w, "helphive_http_request_duration_seconds_sum{route=%q} %g\n", route, stats.seconds)
			fmt.Fprintf(w, "helphive_http_request_duration_seconds_count{route=%q} %d\n", route, stats.count)
		}
		if redis, fallbacks := runtime.RedisStats(); redis != nil {
			fmt.Fprintf(w, "helphive_redis_pool_hits_total %d\nhelphive_redis_pool_misses_total %d\nhelphive_redis_connections %d\nhelphive_redis_fallbacks_total %d\n", redis.Hits, redis.Misses, redis.TotalConns, fallbacks)
		}
		if pool != nil {
			stats := pool.Stats()
			fmt.Fprintf(w, "helphive_db_open_connections %d\nhelphive_db_idle_connections %d\nhelphive_db_in_use_connections %d\nhelphive_db_max_connections %d\n", stats.OpenConnections, stats.Idle, stats.InUse, stats.MaxOpenConnections)
			fmt.Fprintf(w, "helphive_db_wait_total %d\nhelphive_db_wait_seconds_total %g\n", stats.WaitCount, stats.WaitDuration.Seconds())
		}
	})
	return mux
}
