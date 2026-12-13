package config

import (
	"errors"
	"net/url"
	"os"
	"strings"
)

// DatabaseURL reads the PostgreSQL URL. An empty value enables preview-only startup.
func DatabaseURL() (string, error) {
	value := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if value == "" {
		return "", nil
	}

	parsed, err := url.Parse(value)
	if err != nil || parsed.Fragment != "" ||
		(!strings.HasPrefix(value, "postgres://") && !strings.HasPrefix(value, "postgresql://")) {
		return "", errors.New("DATABASE_URL must be a valid postgres:// or postgresql:// URL")
	}
	return value, nil
}
