package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/joho/godotenv"
)

// loadLocalEnv makes the repository-local file authoritative when it exists,
// so local runs are reproducible even if the shell contains stale variables.
// Production deployments can omit .env and inject the environment normally.
func loadLocalEnv() error {
	err := godotenv.Overload()
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("load .env: %w", err)
}
