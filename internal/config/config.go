package config

import (
	"os"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Fudo     FudoConfig  `yaml:"fudo"`
	HTTP     HTTPConfig  `yaml:"http"`
	Agent    AgentConfig `yaml:"agent"`
	Web      WebConfig   `yaml:"web"`
	LogLevel string      `yaml:"log_level"`
}

type FudoConfig struct {
	Login    string `yaml:"login"`
	Password string `yaml:"password"`
	BaseURL  string `yaml:"base_url"`
}

type HTTPConfig struct {
	TimeoutSeconds int `yaml:"timeout_seconds"`
	// MaxRetries is how many times a FUDO call is retried after HTTP 429.
	MaxRetries int `yaml:"max_retries"`
	// RetryBudgetSeconds caps the total wait between those retries per call.
	RetryBudgetSeconds int `yaml:"retry_budget_seconds"`
}

type AgentConfig struct {
	OpenRouterAPIKey string `yaml:"openrouter_api_key"`
	Model            string `yaml:"model"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg := Config{Web: DefaultWeb()} // an older file has no web: section
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}
