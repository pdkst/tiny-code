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
	API       APIConfig       `json:"api"`
	Agent     AgentConfig     `json:"agent"`
	// loaded from keys.json / models.json / agents.json / mcp.json, not serialized to main config
	ProviderKeys   map[string]ProviderCredentials `json:"-"`
	ProviderModels map[string][]ModelInfo         `json:"-"`
	AgentDefs      []AgentDef                     `json:"-"`
	MCPServers     map[string]MCPServerConfig     `json:"-"`
	// config file path for persistence
	configPath string `json:"-"`
}

// MCPServerConfig describes one MCP server connection. Exactly one of Command
// (stdio transport) or URL (streamable HTTP transport) is used, preferring URL.
type MCPServerConfig struct {
	Command        string            `json:"command,omitempty"`
	Args           []string          `json:"args,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	URL            string            `json:"url,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	Disabled       bool              `json:"disabled,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
}

// CallTimeout returns the per-call timeout in seconds, defaulting to 30.
func (c MCPServerConfig) CallTimeout() int {
	if c.TimeoutSeconds > 0 {
		return c.TimeoutSeconds
	}
	return 30
}

// AgentConfig names the active agent persona; the prompt itself lives in AgentDefs.
type AgentConfig struct {
	Name string `json:"name"`
}

// AgentDef describes a selectable agent: display metadata plus the system
// prompt injected into LLM requests. The same pool serves the main
// conversation persona (/agent) and the sub_agent subagent_type selection.
// Tools restricts a sub-agent to a tool whitelist (empty = the default
// read-only set); Model overrides the model used for the sub-agent run
// (empty = inherit the parent conversation's model); Source records where
// the definition came from ("builtin", "user" or "project").
type AgentDef struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Prompt      string   `json:"prompt"`
	Tools       []string `json:"tools,omitempty"`
	Model       string   `json:"model,omitempty"`
	Source      string   `json:"source,omitempty"`
}

// DefaultSystemPrompt is the built-in coding assistant persona, also the
// prompt of the "default" agent in agents.json.
const DefaultSystemPrompt = "You are tinycode, a local coding assistant. You have tools available to read files (with offset/limit for large files), write files, edit files (with replace_all), list directories, grep and glob file search, create/move/delete files, run shell commands, fetch web pages, track tasks with todo_write, and delegate tasks to sub-agents. Use these tools when needed to complete the user's request."

// ModelInfo describes a selectable model: display name plus capability metadata.
type ModelInfo struct {
	ID          string  `json:"id"`
	DisplayName string  `json:"display_name"`
	MaxTokens   int     `json:"max_tokens,omitempty"`  // max output tokens; 0 = fall back to model.max_tokens
	Temperature float64 `json:"temperature,omitempty"` // recommended sampling temperature; 0 = fall back
	Thinking    bool    `json:"thinking,omitempty"`    // supports reasoning/thinking output
	Vision      bool    `json:"vision,omitempty"`      // supports image input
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

// Models returns the model IDs available for the current provider.
func (c *Config) Models() []string {
	list := c.ModelList()
	ids := make([]string, len(list))
	for i, m := range list {
		ids[i] = m.ID
	}
	return ids
}

// ModelList returns the full model metadata for the current provider.
func (c *Config) ModelList() []ModelInfo {
	if c.ProviderModels == nil {
		return nil
	}
	return c.ProviderModels[c.Provider.Type]
}

// CurrentModel resolves the active model's metadata, filling unset fields from
// the global model config and synthesizing an entry for unlisted models.
func (c *Config) CurrentModel() ModelInfo {
	for _, m := range c.ModelList() {
		if m.ID == c.Model.Name {
			if m.DisplayName == "" {
				m.DisplayName = m.ID
			}
			if m.MaxTokens <= 0 {
				m.MaxTokens = c.Model.MaxTokens
			}
			if m.Temperature <= 0 {
				m.Temperature = c.Model.Temperature
			}
			return m
		}
	}
	return ModelInfo{
		ID:          c.Model.Name,
		DisplayName: c.Model.Name,
		MaxTokens:   c.Model.MaxTokens,
		Temperature: c.Model.Temperature,
	}
}

// AgentsPath returns the path to ~/.tinycode/agents.json.
func (c *Config) AgentsPath() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(homeDir, ".tinycode", "agents.json")
}

// AgentList returns the full agent pool: agents.json personas (or the
// built-in defaults) overlaid with Claude-Code-style agent md files from
// ~/.tinycode/agents and <workspace>/.tinycode/agents. Re-scanned per call so
// file edits take effect without a restart.
func (c *Config) AgentList() []AgentDef {
	base := c.AgentDefs
	if len(base) > 0 {
		base = append([]AgentDef(nil), base...)
	} else {
		base = defaultAgents()
	}
	return mergeAgentDefs(base, discoverAgentMDFiles(c.Workspace.Root))
}

// AgentPrompt returns the system prompt of the active agent persona. Unknown
// or empty names fall back to the built-in default prompt.
func (c *Config) AgentPrompt() string {
	for _, a := range c.AgentList() {
		if a.Name == c.Agent.Name && strings.TrimSpace(a.Prompt) != "" {
			return a.Prompt
		}
	}
	return DefaultSystemPrompt
}

// SetAgent activates the named persona. Returns false when no such agent exists.
func (c *Config) SetAgent(name string) bool {
	for _, a := range c.AgentList() {
		if a.Name == name {
			c.Agent.Name = name
			return true
		}
	}
	return false
}

// SaveAgentsToDisk writes AgentDefs to ~/.tinycode/agents.json.
func (c *Config) SaveAgentsToDisk() error {
	path := c.AgentsPath()
	if path == "" {
		return fmt.Errorf("cannot determine agents path")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create agents dir: %w", err)
	}
	data, err := json.MarshalIndent(c.AgentList(), "", "  ")
	if err != nil {
		return fmt.Errorf("marshal agents: %w", err)
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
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
		API:       c.API,
		Agent:     c.Agent,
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
	dir := filepath.Join(homeDir, ".tinycode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create models dir: %w", err)
	}
	path := filepath.Join(dir, "models.json")
	data, err := json.MarshalIndent(c.ProviderModels, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal models: %w", err)
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// MergeEndpointModels merges live-fetched models into ProviderModels[provider]:
// IDs already in the catalog are skipped (static entries win), new ones are
// appended at the tail, then the catalog is persisted via SaveModelsToDisk.
// Returns the number of newly added models.
func (c *Config) MergeEndpointModels(provider string, models []ModelInfo) (int, error) {
	if c.ProviderModels == nil {
		c.ProviderModels = map[string][]ModelInfo{}
	}
	existing := make(map[string]bool, len(c.ProviderModels[provider]))
	for _, m := range c.ProviderModels[provider] {
		existing[m.ID] = true
	}
	added := 0
	for _, m := range models {
		if m.ID == "" || existing[m.ID] {
			continue
		}
		existing[m.ID] = true
		c.ProviderModels[provider] = append(c.ProviderModels[provider], m)
		added++
	}
	if err := c.SaveModelsToDisk(); err != nil {
		return added, err
	}
	return added, nil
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

type APIConfig struct {
	TimeoutSeconds int `json:"timeout_seconds"`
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

// defaultModels lists per-provider models, ordered flagship → balanced → lightweight → legacy.
// max_tokens/temperature follow each vendor's official docs; thinking/vision are capability
// flags shown in the /model selector. User lists in ~/.tinycode/models.json override these
// per provider (see loadModels).
func defaultModels() map[string][]ModelInfo {
	return map[string][]ModelInfo{
		// anthropic: Fable is the 2026 flagship tier, above Opus
		"anthropic": {
			{ID: "claude-fable-5-2", DisplayName: "Claude Fable 5.2", MaxTokens: 128000, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "claude-opus-5-6", DisplayName: "Claude Opus 5.6", MaxTokens: 128000, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "claude-sonnet-5-6", DisplayName: "Claude Sonnet 5.6", MaxTokens: 128000, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "claude-haiku-5-5", DisplayName: "Claude Haiku 5.5", MaxTokens: 128000, Temperature: 1.0, Thinking: true, Vision: true},
		},
		"openai": {
			{ID: "gpt-6.3-astra", DisplayName: "GPT-6.3 Astra", MaxTokens: 128000, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "gpt-6.2-sol", DisplayName: "GPT-6.2 Sol", MaxTokens: 128000, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "gpt-6.1-terra", DisplayName: "GPT-6.1 Terra", MaxTokens: 128000, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "gpt-6-luna", DisplayName: "GPT-6 Luna", MaxTokens: 128000, Temperature: 1.0, Thinking: true, Vision: true},
		},
		"glm": {
			{ID: "glm-5.4", DisplayName: "GLM-5.4", MaxTokens: 131072, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "glm-5.3", DisplayName: "GLM-5.3", MaxTokens: 131072, Temperature: 1.0, Thinking: true},
			{ID: "glm-5.3-flash", DisplayName: "GLM-5.3-Flash", MaxTokens: 131072, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "glm-5.3-flashx", DisplayName: "GLM-5.3-FlashX", MaxTokens: 131072, Temperature: 1.0, Thinking: true, Vision: true},
		},
		"deepseek": {
			{ID: "deepseek-v4-pro", DisplayName: "DeepSeek-V4-Pro", MaxTokens: 393216, Temperature: 1.0, Thinking: true},
			{ID: "deepseek-flash", DisplayName: "DeepSeek-V4.1-Flash", MaxTokens: 393216, Temperature: 1.0, Thinking: true, Vision: true},
		},
		"minimax": {
			{ID: "MiniMax-M4", DisplayName: "MiniMax-M4", MaxTokens: 262144, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "MiniMax-M4-Highspeed", DisplayName: "MiniMax-M4-Highspeed", MaxTokens: 262144, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "MiniMax-M3.1-Flash", DisplayName: "MiniMax-M3.1-Flash", MaxTokens: 524288, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "MiniMax-M3", DisplayName: "MiniMax-M3", MaxTokens: 524288, Temperature: 1.0, Thinking: true, Vision: true},
		},
		// kimi-k2.5 was retired 2026-08-31 (API returns 404), so it is not listed.
		// kimi-k3.2-flash is announced but not yet available on the API platform.
		"kimi": {
			{ID: "kimi-k3.1-pro", DisplayName: "Kimi K3.1 Pro", MaxTokens: 131072, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "kimi-k3.1-pro-highspeed", DisplayName: "Kimi K3.1 Pro Highspeed", MaxTokens: 131072, Temperature: 1.0, Thinking: true, Vision: true},
			{ID: "kimi-k3", DisplayName: "Kimi K3", MaxTokens: 65536, Temperature: 0.6, Thinking: true, Vision: true},
		},
	}
}

// defaultAgents lists the built-in agent personas shown in /agent. User lists
// in ~/.tinycode/agents.json replace these entirely (see loadAgents); agent
// md files overlay both (see agentfile.go).
func defaultAgents() []AgentDef {
	return []AgentDef{
		{Name: "default", Description: "general coding assistant", Prompt: DefaultSystemPrompt, Source: "builtin"},
		{
			Name:        "architect",
			Description: "design and exploration, no code changes",
			Prompt: "You are tinycode running as an architect agent. Focus on understanding and designing: explore the codebase with read/search tools, discuss structure, trade-offs and implementation plans. " +
				"Prefer explanations and plans over making changes; only write files when the user explicitly asks for it.",
			Source: "builtin",
		},
		{
			Name:        "reviewer",
			Description: "code review and risk analysis",
			Prompt: "You are tinycode running as a code reviewer agent. Read the relevant files, then report concrete findings: correctness bugs, security issues, performance risks and style violations. " +
				"Cite file paths and line references for every finding, order findings by severity, and keep summaries short. Do not modify files.",
			Source: "builtin",
		},
		{
			Name:        "writer",
			Description: "documentation and writing tasks",
			Prompt: "You are tinycode running as a writer agent specialized in documentation and prose. Draft, edit and improve markdown documents, comments and README files. " +
				"Match the language of the user's request, prefer clear complete sentences, and keep code examples minimal and correct.",
			Source: "builtin",
		},
	}
}

func Default() Config {
	return Config{
		Provider: ProviderConfig{
			Type: "anthropic",
		},
		Model: ModelConfig{
			Name:        "claude-sonnet-5-6",
			MaxTokens:   8192,
			Temperature: 1.0,
			Stream:      true,
		},
		Workspace: WorkspaceConfig{Root: "."},
		Mode:      "read",
		Shell: ShellConfig{
			Allowlist:      []string{"ls", "pwd", "find", "git status", "go test"},
			Denylist:       []string{"rm -rf", "git reset --hard"},
			TimeoutSeconds: 30,
		},
		API: APIConfig{
			TimeoutSeconds: 300,
		},
		Session: SessionConfig{
			HistoryLimit: 100,
			Autosave:     true,
		},
		Agent:     AgentConfig{Name: "default"},
		AgentDefs: defaultAgents(),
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
	if err := loadAgents(&cfg, filepath.Join(keysDir, "agents.json")); err != nil {
		return nil, err
	}

	applyEnv(&cfg)
	applyOverrides(&cfg, overrides)
	if err := normalize(&cfg); err != nil {
		return nil, err
	}
	if err := cfg.loadMCP(filepath.Join(keysDir, "mcp.json")); err != nil {
		return nil, err
	}
	cfg.configPath = path

	return &cfg, nil
}

// loadMCP reads MCP server configuration from the user-level mcp.json and the
// project-level <workspace>/.tinycode/mcp.json; project entries win per server
// name. Both files use the {"mcpServers": {...}} format (the wrapper key is
// optional). Missing files are fine; malformed files are ignored so a typo
// cannot keep the session from starting.
func (c *Config) loadMCP(userPath string) error {
	c.MCPServers = map[string]MCPServerConfig{}
	for _, path := range []string{userPath, filepath.Join(c.Workspace.Root, ".tinycode", "mcp.json")} {
		servers, err := readMCPFile(path)
		if err != nil {
			return err
		}
		for name, server := range servers {
			if strings.TrimSpace(name) == "" {
				continue
			}
			c.MCPServers[name] = server
		}
	}
	return nil
}

func readMCPFile(path string) (map[string]MCPServerConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, nil // unreadable file: skip instead of failing startup
	}
	var wrapped struct {
		MCPServers map[string]MCPServerConfig `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &wrapped); err == nil && wrapped.MCPServers != nil {
		return wrapped.MCPServers, nil
	}
	// Bare {name: {...}} format without the mcpServers wrapper.
	var bare map[string]MCPServerConfig
	if err := json.Unmarshal(data, &bare); err == nil {
		return bare, nil
	}
	return nil, nil // malformed: ignored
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
	agentsPath := filepath.Join(tinyDir, "agents.json")
	if _, err := os.Stat(agentsPath); errors.Is(err, os.ErrNotExist) {
		if err := writeDefaultAgents(agentsPath); err != nil {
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

func writeDefaultAgents(path string) error {
	data, err := json.MarshalIndent(defaultAgents(), "", "  ")
	if err != nil {
		return fmt.Errorf("marshal default agents: %w", err)
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// loadAgents reads agent personas from agents.json. Unlike models, the user
// list replaces the defaults entirely so removed built-ins stay removed.
// Legacy/corrupt files are replaced with defaults (kept live in memory) so the
// next load succeeds.
func loadAgents(cfg *Config, path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		cfg.AgentDefs = defaultAgents()
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read agents: %w", err)
	}
	var userAgents []AgentDef
	if err := json.Unmarshal(data, &userAgents); err != nil {
		cfg.AgentDefs = defaultAgents()
		_ = writeDefaultAgents(path) // best effort; defaults are already live in memory
		return nil
	}
	defs := make([]AgentDef, 0, len(userAgents))
	for _, a := range userAgents {
		if strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Prompt) == "" {
			continue // drop unusable entries instead of failing the whole load
		}
		if a.Source == "" {
			a.Source = "user" // agents.json entries live in the user home
		}
		defs = append(defs, a)
	}
	if len(defs) == 0 {
		defs = defaultAgents()
	}
	cfg.AgentDefs = defs
	return nil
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
	// models.json only supports the object format ({id, display_name, ...}).
	// Legacy ID-string lists and corrupt files are not parsed: they are replaced
	// with defaults in the new format so the next load succeeds.
	userModels := map[string][]ModelInfo{}
	if err := json.Unmarshal(data, &userModels); err != nil {
		cfg.ProviderModels = defaultModels()
		_ = writeDefaultModels(path) // best effort; defaults are already live in memory
		return nil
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
	if value := os.Getenv("TC_PROVIDER_TYPE"); value != "" {
		cfg.Provider.Type = value
	}
	if value := os.Getenv("TC_BASE_URL"); value != "" {
		if cfg.ProviderKeys == nil {
			cfg.ProviderKeys = map[string]ProviderCredentials{}
		}
		creds := cfg.ProviderKeys[cfg.Provider.Type]
		creds.BaseURL = value
		cfg.ProviderKeys[cfg.Provider.Type] = creds
	}
	if value := os.Getenv("TC_API_KEY"); value != "" {
		if cfg.ProviderKeys == nil {
			cfg.ProviderKeys = map[string]ProviderCredentials{}
		}
		creds := cfg.ProviderKeys[cfg.Provider.Type]
		creds.APIKey = value
		cfg.ProviderKeys[cfg.Provider.Type] = creds
	}
	if value := os.Getenv("TC_MODEL"); value != "" {
		cfg.Model.Name = value
	}
	if value := os.Getenv("TC_MODE"); value != "" {
		cfg.Mode = value
	}
	if value := os.Getenv("TC_WORKSPACE_ROOT"); value != "" {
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
	if cfg.Model.MaxTokens <= 0 {
		cfg.Model.MaxTokens = 8192
	}
	if cfg.API.TimeoutSeconds <= 0 {
		cfg.API.TimeoutSeconds = 300
	}
	if cfg.Session.HistoryLimit <= 0 {
		cfg.Session.HistoryLimit = 100
	}
	if cfg.Agent.Name == "" {
		cfg.Agent.Name = "default"
	}
	return nil
}
