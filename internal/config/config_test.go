package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	content := `
fudo:
  login: test@example.com
  password: "secret"
  base_url: https://api.fu.do
http:
  timeout_seconds: 30
  max_retries: 3
  retry_budget_seconds: 90
agent:
  openrouter_api_key: "key123"
  model: "qwen/qwen3-235b-a22b:free"
log_level: info
`
	path := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Fudo.Login != "test@example.com" {
		t.Errorf("Login = %q, want test@example.com", cfg.Fudo.Login)
	}
	if cfg.HTTP.TimeoutSeconds != 30 {
		t.Errorf("TimeoutSeconds = %d, want 30", cfg.HTTP.TimeoutSeconds)
	}
	if cfg.HTTP.MaxRetries != 3 || cfg.HTTP.RetryBudgetSeconds != 90 {
		t.Errorf("retry = %d/%ds, want 3/90s", cfg.HTTP.MaxRetries, cfg.HTTP.RetryBudgetSeconds)
	}
	if cfg.Agent.Model != "qwen/qwen3-235b-a22b:free" {
		t.Errorf("Model = %q, want qwen/qwen3-235b-a22b:free", cfg.Agent.Model)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want info", cfg.LogLevel)
	}
}

func TestLoad_MissingFile(t *testing.T) {
	_, err := Load("/nonexistent/config.yml")
	if err == nil {
		t.Error("expected error for missing file, got nil")
	}
}
