// Package config reads settings for the Go backend.
package config

import (
	"cmp"
	"net"
	"os"
)

// HTTPAddress preserves the existing host and port environment variables.
func HTTPAddress() string {
	host := cmp.Or(os.Getenv("HOST"), os.Getenv("BIND_HOST"), "0.0.0.0")
	port := cmp.Or(os.Getenv("PORT"), "8080")
	return net.JoinHostPort(host, port)
}
