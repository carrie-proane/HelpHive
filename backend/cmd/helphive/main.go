package main

import (
	"context"
	"database/sql"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/config"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/httpapi"
	"github.com/carrie-proane/HelpHive/backend/internal/postgres"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	public, err := config.OpenPublicRoot()
	if err != nil {
		return err
	}
	defer public.Close()

	databaseURL, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	pool, err := postgres.Open(databaseURL)
	if err != nil {
		return err
	}
	var sessions *account.Sessions
	if pool != nil {
		defer pool.Close()
		if secret := os.Getenv("JWT_SECRET"); secret != "" {
			sessions, err = account.NewSessions(postgres.NewAccountStore(pool), secret)
			if err != nil {
				return err
			}
		}
	}

	runtime := dispatch.OpenRuntime()
	defer runtime.Close()
	var metrics httpapi.Metrics
	if addr := os.Getenv("METRICS_ADDR"); addr != "" {
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		monitor := &http.Server{Handler: metrics.Handler(pool, runtime), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
		defer monitor.Close()
		go func() {
			if err := monitor.Serve(listener); err != nil && err != http.ErrServerClosed {
				slog.Error("metrics listener stopped", "error", err)
			}
		}()
	}
	server := &http.Server{
		Addr:              config.HTTPAddress(),
		IdleTimeout:       90 * time.Second,
		Handler:           metrics.Observe(httpapi.NewRouter(public, pool, sessions, runtime)),
		ReadHeaderTimeout: 5 * time.Second,
	}
	return serve(server, pool, runtime, os.Getenv("SEED_DEMO_DATA") == "true")
}

func serve(server *http.Server, pool *sql.DB, runtime dispatch.Runtime, seedDemo bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server.BaseContext = func(net.Listener) context.Context {
		return httpapi.WithDispatchShutdown(context.Background(), ctx.Done())
	}

	if pool != nil {
		workerDone := make(chan struct{})
		go func() {
			defer close(workerDone)
			setupDatabase(ctx, pool, seedDemo)
			if ctx.Err() != nil {
				return
			}
			if runtime.Err != nil {
				log.Printf("Automatic task dispatch configuration is invalid: %v", runtime.Err)
				return
			}
			postgres.NewTaskStore(pool).RunTaskDispatchQueue(ctx, runtime.Config)
		}()
		defer func() {
			stop()
			<-workerDone
		}()
	}

	stopped := make(chan error, 1)
	log.Printf("Starting HelpHive HTTP server on %s", server.Addr)
	go func() {
		stopped <- server.ListenAndServe()
	}()

	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
		stop()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		return nil
	}
}

func setupDatabase(ctx context.Context, pool *sql.DB, seedDemo bool) {
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := postgres.Bootstrap(attempt, pool, seedDemo)
		cancel()
		if err == nil {
			log.Print("HelpHive database schema is ready")
			return
		}
		if ctx.Err() != nil {
			return
		}
		log.Printf("Database setup will retry: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
