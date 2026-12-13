package main

import (
	"cmp"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/httpapi"
)

func main() {
	host := cmp.Or(os.Getenv("HOST"), os.Getenv("BIND_HOST"), "0.0.0.0")
	port := cmp.Or(os.Getenv("PORT"), "8080")
	server := &http.Server{
		Addr:              net.JoinHostPort(host, port),
		Handler:           newHandler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("Starting HelpHive HTTP server on %s", server.Addr)
	if err := server.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

func newHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", httpapi.Health)
	return mux
}
