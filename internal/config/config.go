package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Config struct {
	Provider  ProviderConfig  `json:"provider"`
	Model     ModelConfig     `json:"model"`
	Workspace WorkspaceConfig `json:"workspace"`
	Mode      string          `json:"mode"`
	Shell     ShellConfig     `json:"shell"`
	Session   SessionConfig   `json:"session"`
	// loaded from keys.json / models.json, not serialized to main config
	ProviderKeys   map[string]ProviderCredentials `json:"-"`
	ProviderModels map[string][]string            `json:"-"`
	// config file path for persistence
	configPath string `json:"-"`
}

// ProviderCredentials holds the API key and base URL for a provider.
type ProviderCredentials struct {
	Type    string `json:"type"`
	APIKey  string `json:"api_key"`
	BaseURL string `json:"base_url"`
}

// APIKey returns the API key for the current provider.
func (c *Config) APIKey() string {
	if c.ProviderKeys == nil {
		return ""
	}
	return c.ProviderKeys[c.Provider.Type].APIKey
}

// BaseURL returns the base URL for the current provider.
func (c *Config) BaseURL() string {
	if c.ProviderKeys == nil {
		return ""
	}
	return c.ProviderKeys[c.Provider.Type].BaseURL
}

// Models returns the available model list for the current provider.
func (c *Config) Models() []string {
	if c.ProviderModels == nil {
		return nil
	}
	return c.ProviderModels[c.Provider.Type]
}

// KeysPath returns the path to ~/.tinycode/keys.json.
func (c *Config) KeysPath() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(homeDir, ".tinycode", "keys.json")
}

// SaveKeysToDisk writes ProviderKeys to ~/.tinycode/keys.json.
func (c *Config) SaveKeysToDisk() error {
	path := c.KeysPath()
	if path == "" {
		return fmt.Errorf("cannot determine keys path")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create keys dir: %w", err)
	}
	data, err := json.MarshalIndent(c.ProviderKeys, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal provider keys: %w", err)
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// SaveConfigToDisk writes the main config (Provider.Type, Model.Name etc.) to the config file.
func (c *Config) SaveConfigToDisk() error {
	if c.configPath == "" {
		return fmt.Errorf("config path not set")
	}
	clone := Config{
		Provider:  c.Provider,
		Model:     c.Model,
		Workspace: c.Workspace,
		Mode:      c.Mode,
		Shell:     c.Shell,
		Session:   c.Session,
	}
	data, err := json.MarshalIndent(clone, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	return os.WriteFile(c.configPath, append(data, '\n'), 0o644)
}

// SaveModelsToDisk writes ProviderModels to ~/.tinycode/models.json.
func (c *Config) SaveModelsToDisk() error {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("get home dir: %w", err)
	}
	path := filepath.Join(homeDir, ".tinycode", "models.json")
	data, err := json.MarshalIndent(c.ProviderModels, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal models: %w", err)
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// SetProviderKey updates the API key for a provider in ProviderKeys.
func (c *Config) SetProviderKey(provider, key string) {
	if c.ProviderKeys == nil {
		c.ProviderKeys = map[string]ProviderCredentials{}
	}
	creds := c.ProviderKeys[provider]
	creds.APIKey = key
	c.ProviderKeys[provider] = creds
}

// SetProviderURL updates the base URL for a provider in ProviderKeys.
func (c *Config) SetProviderURL(provider, url string) {
	if c.ProviderKeys == nil {
		c.ProviderKeys = map[string]ProviderCredentials{}
	}
	creds := c.ProviderKeys[provider]
	creds.BaseURL = url
	c.ProviderKeys[provider] = creds
}

// ProviderList returns the sorted list of configured provider names.
func (c *Config) ProviderList() []string {
	if c.ProviderKeys == nil {
		return nil
	}
	list := make([]string, 0, len(c.ProviderKeys))
	for k := range c.ProviderKeys {
		list = append(list, k)
	}
	sort.Strings(list)
	return list
}

// ProviderType returns the protocol/SDK type for the current provider.
// It reads the Type field from ProviderCredentials when set, falling back to Provider.Type.
func (c *Config) ProviderType() string {
	if c.ProviderKeys != nil {
		if creds, ok := c.ProviderKeys[c.Provider.Type]; ok && creds.Type != "" {
			return creds.Type
		}
	}
	return c.Provider.Type
}

type ProviderConfig struct {
	Type string `json:"type"`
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

func defaultKeys() map[string]ProviderCredentials {
	return map[string]ProviderCredentials{
		"anthropic": {Type: "anthropic", BaseURL: "https://api.anthropic.com"},
		"openai":    {Type: "openai", BaseURL: "https://api.openai.com/v1"},
		"glm":       {Type: "openai", BaseURL: "https://open.bigmodel.cn/api/paas/v4"},
		"deepseek":  {Type: "openai", BaseURL: "https://api.deepseek.com/v1"},
		"minimax":   {Type: "openai", BaseURL: "https://api.minimax.chat/v1"},
		"kimi":      {Type: "openai", BaseURL: "https://api.moonshot.cn/v1"},
	}
}

func defaultModels() map[string][]string {
	return map[string][]string{
		"anthropic": {"claude-opus-4-7", "claude-sonnet-4-7", "claude-haiku-4-5"},
		"openai":    {"gpt-5.5-codex", "gpt-5.3-codex", "gpt-5.3-codex-spark"},
		"glm":       {"glm-5.1", "glm-5", "glm-4.7"},
		"deepseek":  {"deepseek-v4-pro", "deepseek-v4-flash", "deepseek-r1-0528"},
		"minimax":   {"MiniMax-M2.7", "minimax/minimax-m2.5", "MiniMax-Text-01"},
		"kimi":      {"kimi-k2.6", "kimi-k2.5", "moonshot-v1-128k"},
	}
}

func Default() Config {
	return Config{
		Provider: ProviderConfig{
			Type: "anthropic",
		},
		Model: ModelConfig{
			Name:        "claude-sonnet-4-5",
			MaxTokens:   4096,
			Temperature: 0.2,
			Stream:      true,
		},
		Workspace: WorkspaceConfig{Root: "."},
		Mode:      "read",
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

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("get home dir: %w", err)
	}
	keysDir := filepath.Join(homeDir, ".tinycode")
	if err := loadKeys(&cfg, filepath.Join(keysDir, "keys.json")); err != nil {
		return nil, err
	}
	if err := loadModels(&cfg, filepath.Join(keysDir, "models.json")); err != nil {
		return nil, err
	}

	applyEnv(&cfg)
	applyOverrides(&cfg, overrides)
	if err := normalize(&cfg); err != nil {
		return nil, err
	}
	cfg.configPath = path

	return &cfg, nil
}

func WriteDefault(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	cfg := Default()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal default config: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		return err
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("get home dir: %w", err)
	}
	tinyDir := filepath.Join(homeDir, ".tinycode")
	if err := os.MkdirAll(tinyDir, 0o755); err != nil {
		return fmt.Errorf("create ~/.tinycode dir: %w", err)
	}
	keysPath := filepath.Join(tinyDir, "keys.json")
	if _, err := os.Stat(keysPath); errors.Is(err, os.ErrNotExist) {
		if err := writeDefaultKeys(keysPath); err != nil {
			return err
		}
	}
	modelsPath := filepath.Join(tinyDir, "models.json")
	if _, err := os.Stat(modelsPath); errors.Is(err, os.ErrNotExist) {
		if err := writeDefaultModels(modelsPath); err != nil {
			return err
		}
	}
	return nil
}

func writeDefaultKeys(path string) error {
	data, err := json.MarshalIndent(defaultKeys(), "", "  ")
	if err != nil {
		return fmt.Errorf("marshal default keys: %w", err)
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func writeDefaultModels(path string) error {
	data, err := json.MarshalIndent(defaultModels(), "", "  ")
	if err != nil {
		return fmt.Errorf("marshal default models: %w", err)
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func loadKeys(cfg *Config, path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		cfg.ProviderKeys = defaultKeys()
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read keys: %w", err)
	}
	// Parse user keys, then merge with defaults to ensure all providers have entries
	userKeys := map[string]ProviderCredentials{}
	if err := json.Unmarshal(data, &userKeys); err != nil {
		return fmt.Errorf("parse keys: %w", err)
	}
	defaults := defaultKeys()
	// Start with defaults, overlay user values
	cfg.ProviderKeys = defaults
	for k, v := range userKeys {
		cfg.ProviderKeys[k] = v
	}
	return nil
}

func loadModels(cfg *Config, path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		cfg.ProviderModels = defaultModels()
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read models: %w", err)
	}
	// Parse user models, then merge with defaults
	// If a provider's list is [] (empty array), fall back to defaults for that provider
	userModels := map[string][]string{}
	if err := json.Unmarshal(data, &userModels); err != nil {
		return fmt.Errorf("parse models: %w", err)
	}
	defaults := defaultModels()
	// Start with defaults, overlay user values (empty [] → keep defaults)
	cfg.ProviderModels = defaults
	for k, v := range userModels {
		if len(v) > 0 {
			cfg.ProviderModels[k] = v
		}
		// len(v) == 0 means user explicitly set [] → fall back to defaults, already set above
	}
	return nil
}

func applyEnv(cfg *Config) {
	if value := os.Getenv("TINY_CODE_PROVIDER_TYPE"); value != "" {
		cfg.Provider.Type = value
	}
	if value := os.Getenv("TINY_CODE_BASE_URL"); value != "" {
		if cfg.ProviderKeys == nil {
			cfg.ProviderKeys = map[string]ProviderCredentials{}
		}
		creds := cfg.ProviderKeys[cfg.Provider.Type]
		creds.BaseURL = value
		cfg.ProviderKeys[cfg.Provider.Type] = creds
	}
	if value := os.Getenv("TINY_CODE_API_KEY"); value != "" {
		if cfg.ProviderKeys == nil {
			cfg.ProviderKeys = map[string]ProviderCredentials{}
		}
		creds := cfg.ProviderKeys[cfg.Provider.Type]
		creds.APIKey = value
		cfg.ProviderKeys[cfg.Provider.Type] = creds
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