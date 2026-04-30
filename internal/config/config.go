package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Provider  ProviderConfig  `json:"provider"`
	Model     ModelConfig     `json:"model"`
	Workspace WorkspaceConfig `json:"workspace"`
	Mode      string          `json:"mode"`
	Shell     ShellConfig     `json:"shell"`
	Session   SessionConfig   `json:"session"`
}

type ProviderConfig struct {
	Type    string `json:"type"`
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
}

type ModelConfig struct {
	Name        string  `json:"name"`
	MaxTokens   int     `json:"max_tokens"`
	Temperature float64 `json:"temperature"`
	Stream      bool    `json:"stream"`
}

type WorkspaceConfig struct {
	Root string `json:"root"`
}

type ShellConfig struct {
	Allowlist      []string `json:"allowlist"`
	Denylist       []string `json:"denylist"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

type SessionConfig struct {
	HistoryLimit int  `json:"history_limit"`
	Autosave     bool `json:"autosave"`
}

type Overrides struct {
	Workdir string
	Mode    string
}

func Default() Config {
	return Config{
		Provider: ProviderConfig{
			Type:    "anthropic",
			BaseURL: "https://api.anthropic.com",
		},
		Model: ModelConfig{
			Name:        "claude-sonnet-4-5",
			MaxTokens:   4096,
			Temperature: 0.2,
			Stream:      true,
		},
		Workspace: WorkspaceConfig{Root: "."},
		Mode:      "plan",
		Shell: ShellConfig{
			Allowlist:      []string{"ls", "pwd", "find", "git status", "go test"},
			Denylist:       []string{"rm -rf", "git reset --hard"},
			TimeoutSeconds: 30,
		},
		Session: SessionConfig{
			HistoryLimit: 100,
			Autosave:     true,
		},
	}
}

func Load(path string, overrides Overrides) (*Config, error) {
	if path == "" {
		return nil, errors.New("config path is required")
	}

	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := WriteDefault(path); err != nil {
			return nil, err
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	cfg := Default()
	if len(strings.TrimSpace(string(data))) > 0 {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return nil, fmt.Errorf("parse config: %w", err)
		}
	}

	applyEnv(&cfg)
	applyOverrides(&cfg, overrides)
	if err := normalize(&cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func WriteDefault(path string) error {
	cfg := Default()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal default config: %w", err)
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func applyEnv(cfg *Config) {
	if value := os.Getenv("TINY_CODE_PROVIDER_TYPE"); value != "" {
		cfg.Provider.Type = value
	}
	if value := os.Getenv("TINY_CODE_BASE_URL"); value != "" {
		cfg.Provider.BaseURL = value
	}
	if value := os.Getenv("TINY_CODE_API_KEY"); value != "" {
		cfg.Provider.APIKey = value
	}
	if value := os.Getenv("TINY_CODE_MODEL"); value != "" {
		cfg.Model.Name = value
	}
	if value := os.Getenv("TINY_CODE_MODE"); value != "" {
		cfg.Mode = value
	}
	if value := os.Getenv("TINY_CODE_WORKSPACE_ROOT"); value != "" {
		cfg.Workspace.Root = value
	}
}

func applyOverrides(cfg *Config, overrides Overrides) {
	if overrides.Workdir != "" {
		cfg.Workspace.Root = overrides.Workdir
	}
	if overrides.Mode != "" {
		cfg.Mode = overrides.Mode
	}
}

func normalize(cfg *Config) error {
	if cfg.Provider.Type == "" {
		return errors.New("provider.type is required")
	}
	if cfg.Model.Name == "" {
		return errors.New("model.name is required")
	}
	if cfg.Workspace.Root == "" {
		cfg.Workspace.Root = "."
	}
	root, err := filepath.Abs(cfg.Workspace.Root)
	if err != nil {
		return fmt.Errorf("resolve workspace root: %w", err)
	}
	cfg.Workspace.Root = root
	if cfg.Shell.TimeoutSeconds <= 0 {
		cfg.Shell.TimeoutSeconds = 30
	}
	if cfg.Session.HistoryLimit <= 0 {
		cfg.Session.HistoryLimit = 100
	}
	return nil
}
