package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadWritesDefaultAndAppliesOverrides(t *testing.T) {
	t.Setenv("TINY_CODE_MODEL", "env-model")
	t.Setenv("TINY_CODE_API_KEY", "test-key")
	root := t.TempDir()
	configPath := filepath.Join(root, "configs", "config.json")

	cfg, err := Load(configPath, Overrides{Workdir: root, Mode: "read"})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	if cfg.Model.Name != "env-model" {
		t.Fatalf("expected env override model, got %q", cfg.Model.Name)
	}
	if cfg.Mode != "read" {
		t.Fatalf("expected mode override, got %q", cfg.Mode)
	}
	if cfg.Workspace.Root != root {
		t.Fatalf("expected workspace root %q, got %q", root, cfg.Workspace.Root)
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("expected config file to be created: %v", err)
	}
}

func TestSaveConfigToDisk(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	cfg := Default()
	cfg.Provider.Type = "openai"
	cfg.Model.Name = "gpt-5.5-codex"
	cfg.configPath = configPath

	if err := cfg.SaveConfigToDisk(); err != nil {
		t.Fatalf("SaveConfigToDisk returned error: %v", err)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	var loaded Config
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("parse saved config: %v", err)
	}
	if loaded.Provider.Type != "openai" {
		t.Fatalf("expected provider openai, got %q", loaded.Provider.Type)
	}
	if loaded.Model.Name != "gpt-5.5-codex" {
		t.Fatalf("expected model gpt-5.5-codex, got %q", loaded.Model.Name)
	}
	// ProviderKeys and ProviderModels should not be serialized
	if loaded.ProviderKeys != nil {
		t.Fatal("expected ProviderKeys to be nil in saved config")
	}
	if loaded.ProviderModels != nil {
		t.Fatal("expected ProviderModels to be nil in saved config")
	}
}

func TestSaveConfigToDiskNoPath(t *testing.T) {
	cfg := Default()
	cfg.configPath = ""
	if err := cfg.SaveConfigToDisk(); err == nil {
		t.Fatal("expected error when configPath is empty")
	}
}

func TestSaveModelsToDisk(t *testing.T) {
	cfg := Default()
	cfg.ProviderModels = map[string][]string{
		"anthropic": {"claude-opus-4-7"},
		"openai":    {"gpt-5.5-codex", "gpt-5.3-codex"},
	}
	if err := cfg.SaveModelsToDisk(); err != nil {
		t.Fatalf("SaveModelsToDisk returned error: %v", err)
	}
	homeDir, _ := os.UserHomeDir()
	path := filepath.Join(homeDir, ".tinycode", "models.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read saved models: %v", err)
	}
	var loaded map[string][]string
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("parse saved models: %v", err)
	}
	if len(loaded["anthropic"]) != 1 || loaded["anthropic"][0] != "claude-opus-4-7" {
		t.Fatalf("expected anthropic models [claude-opus-4-7], got %v", loaded["anthropic"])
	}
}

func TestLoadModelsEmptyArrayFallback(t *testing.T) {
	root := t.TempDir()
	// Create models.json with empty array for anthropic and custom list for openai
	modelsData := map[string][]string{
		"anthropic": {},
		"openai":    {"gpt-custom"},
	}
	data, _ := json.MarshalIndent(modelsData, "", "  ")
	modelsPath := filepath.Join(root, "models.json")
	os.WriteFile(modelsPath, append(data, '\n'), 0o644)

	cfg := Default()
	if err := loadModels(&cfg, modelsPath); err != nil {
		t.Fatalf("loadModels returned error: %v", err)
	}
	// anthropic should fall back to defaults (empty [] means "use defaults")
	defaultAnthropic := defaultModels()["anthropic"]
	if len(cfg.ProviderModels["anthropic"]) != len(defaultAnthropic) {
		t.Fatalf("expected anthropic to fall back to defaults (%d models), got %d models: %v",
			len(defaultAnthropic), len(cfg.ProviderModels["anthropic"]), cfg.ProviderModels["anthropic"])
	}
	// openai should use user's custom list
	if cfg.ProviderModels["openai"][0] != "gpt-custom" {
		t.Fatalf("expected openai first model gpt-custom, got %q", cfg.ProviderModels["openai"][0])
	}
}

func TestLoadKeysMergesWithDefaults(t *testing.T) {
	root := t.TempDir()
	// Create keys.json with only openai entry
	keysData := map[string]ProviderCredentials{
		"openai": {Type: "openai", APIKey: "my-openai-key", BaseURL: "https://api.openai.com/v1"},
	}
	data, _ := json.MarshalIndent(keysData, "", "  ")
	keysPath := filepath.Join(root, "keys.json")
	os.WriteFile(keysPath, append(data, '\n'), 0o644)

	cfg := Default()
	if err := loadKeys(&cfg, keysPath); err != nil {
		t.Fatalf("loadKeys returned error: %v", err)
	}
	// openai should use user's key
	if cfg.ProviderKeys["openai"].APIKey != "my-openai-key" {
		t.Fatalf("expected openai key 'my-openai-key', got %q", cfg.ProviderKeys["openai"].APIKey)
	}
	// anthropic should still have defaults (from merge)
	if _, ok := cfg.ProviderKeys["anthropic"]; !ok {
		t.Fatal("expected anthropic to exist from defaults merge")
	}
	// All 6 providers should be present
	if len(cfg.ProviderKeys) < 6 {
		t.Fatalf("expected at least 6 providers after merge, got %d", len(cfg.ProviderKeys))
	}
}
