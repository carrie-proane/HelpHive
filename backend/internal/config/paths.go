package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// OpenPublicRoot opens the frontend directory relative to the repository or backend.
// Set HELPHIVE_PUBLIC_DIR when starting the server from another directory.
func OpenPublicRoot() (*os.Root, error) {
	if dir := os.Getenv("HELPHIVE_PUBLIC_DIR"); dir != "" {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, fmt.Errorf("open HELPHIVE_PUBLIC_DIR: %w", err)
		}
		return root, nil
	}

	for _, dir := range []string{
		filepath.Join("frontend", "public"),
		filepath.Join("..", "frontend", "public"),
	} {
		root, err := os.OpenRoot(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("open public frontend: %w", err)
		}
		return root, nil
	}

	return nil, errors.New("frontend/public not found; start from the repository or backend directory, or set HELPHIVE_PUBLIC_DIR")
}
