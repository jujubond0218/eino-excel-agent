package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadLocalEnv(t *testing.T) {
	const key = "EINO_EXCEL_AGENT_ENV_TEST"
	t.Setenv(key, "stale-shell-value")

	t.Chdir(t.TempDir())
	if err := os.WriteFile(filepath.Join(".env"), []byte(key+"=loaded\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadLocalEnv(); err != nil {
		t.Fatal(err)
	}
	if value := os.Getenv(key); value != "loaded" {
		t.Fatalf("expected .env to override stale shell value, got %q", value)
	}
}

func TestLoadLocalEnvAllowsMissingFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := loadLocalEnv(); err != nil {
		t.Fatalf("missing .env should be optional: %v", err)
	}
}
