package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadWritesDefaultAndAppliesOverrides(t *testing.T) {
	t.Setenv("TC_MODEL", "env-model")
	t.Setenv("TC_API_KEY", "test-key")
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
	// 隔离真实 home：此前该测试会覆写用户机器上的 ~/.tinycode/models.json。
	t.Setenv("HOME", t.TempDir())
	cfg := Default()
	cfg.ProviderModels = map[string][]ModelInfo{
		"anthropic": {{ID: "claude-opus-4-7", DisplayName: "Claude Opus 4.7", MaxTokens: 64000, Temperature: 1.0, Thinking: true, Vision: true}},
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
	var loaded map[string][]ModelInfo
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("parse saved models: %v", err)
	}
	if len(loaded["anthropic"]) != 1 {
		t.Fatalf("expected 1 anthropic model, got %v", loaded["anthropic"])
	}
	got := loaded["anthropic"][0]
	if got.ID != "claude-opus-4-7" || got.DisplayName != "Claude Opus 4.7" || got.MaxTokens != 64000 || !got.Thinking || !got.Vision {
		t.Fatalf("unexpected model info after round-trip: %+v", got)
	}
}

func TestMergeEndpointModels(t *testing.T) {
	// 隔离真实 home：MergeEndpointModels 落盘写 ~/.tinycode/models.json，
	// 不能覆盖用户机器上的静态模型清单。
	t.Setenv("HOME", t.TempDir())
	cfg := Default()
	cfg.Provider.Type = "glm"
	cfg.ProviderModels = map[string][]ModelInfo{
		"glm": {{ID: "glm-5.3", DisplayName: "GLM 5.3"}},
	}
	added, err := cfg.MergeEndpointModels("glm", []ModelInfo{
		{ID: "glm-5.3", DisplayName: "GLM 5.3"}, // 已存在 → 跳过
		{ID: "glm-4.7-airx", DisplayName: "GLM 4.7 AirX"},
		{ID: "", DisplayName: "ghost"}, // 空 ID → 跳过
		{ID: "glm-4-lite"},             // 新增，无 display name
	})
	if err != nil {
		t.Fatalf("MergeEndpointModels: %v", err)
	}
	if added != 2 {
		t.Fatalf("expected 2 added, got %d", added)
	}
	list := cfg.ProviderModels["glm"]
	if len(list) != 3 || list[0].ID != "glm-5.3" || list[1].ID != "glm-4.7-airx" || list[2].ID != "glm-4-lite" {
		t.Fatalf("unexpected merged list: %+v", list)
	}
	homeDir, _ := os.UserHomeDir()
	data, err := os.ReadFile(filepath.Join(homeDir, ".tinycode", "models.json"))
	if err != nil {
		t.Fatalf("read persisted models.json: %v", err)
	}
	var loaded map[string][]ModelInfo
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("parse persisted models.json: %v", err)
	}
	if len(loaded["glm"]) != 3 {
		t.Fatalf("expected 3 glm models on disk, got %d", len(loaded["glm"]))
	}
}

func TestLoadModelsEmptyArrayFallback(t *testing.T) {
	root := t.TempDir()
	// Create models.json with empty array for anthropic and a custom object list for openai
	modelsData := map[string][]ModelInfo{
		"anthropic": {},
		"openai":    {{ID: "gpt-custom", DisplayName: "GPT Custom", MaxTokens: 8192}},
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
	// openai should use the user's custom list
	openai := cfg.ProviderModels["openai"]
	if len(openai) != 1 || openai[0].ID != "gpt-custom" || openai[0].DisplayName != "GPT Custom" {
		t.Fatalf("expected openai first model gpt-custom, got %+v", openai)
	}
}

func TestLoadModelsLegacyFormatOverwritten(t *testing.T) {
	root := t.TempDir()
	// Legacy format stores plain ID strings; it must be replaced, not parsed.
	modelsData := map[string][]string{
		"anthropic": {"claude-sonnet-5", "my-finetune"},
	}
	data, _ := json.MarshalIndent(modelsData, "", "  ")
	modelsPath := filepath.Join(root, "models.json")
	os.WriteFile(modelsPath, append(data, '\n'), 0o644)

	cfg := Default()
	if err := loadModels(&cfg, modelsPath); err != nil {
		t.Fatalf("loadModels returned error: %v", err)
	}
	// In-memory config falls back to full defaults
	want := defaultModels()
	if len(cfg.ProviderModels["anthropic"]) != len(want["anthropic"]) {
		t.Fatalf("expected defaults after overwrite, got %v", cfg.ProviderModels["anthropic"])
	}
	// The file on disk is rewritten in the new format so the next load succeeds
	rewritten, err := os.ReadFile(modelsPath)
	if err != nil {
		t.Fatalf("read rewritten models: %v", err)
	}
	var loaded map[string][]ModelInfo
	if err := json.Unmarshal(rewritten, &loaded); err != nil {
		t.Fatalf("rewritten models not in new format: %v", err)
	}
	if len(loaded["anthropic"]) != len(want["anthropic"]) || loaded["anthropic"][0].ID != want["anthropic"][0].ID {
		t.Fatalf("unexpected rewritten anthropic models: %v", loaded["anthropic"])
	}
}

func TestCurrentModelResolvesMetadata(t *testing.T) {
	cfg := Default()
	cfg.Provider.Type = "anthropic"
	cfg.ProviderModels = defaultModels()
	cfg.Model.Name = "claude-sonnet-5-6"
	m := cfg.CurrentModel()
	if m.DisplayName != "Claude Sonnet 5.6" || m.MaxTokens != 128000 || m.Temperature != 1.0 || !m.Thinking || !m.Vision {
		t.Fatalf("expected full metadata for claude-sonnet-5-6, got %+v", m)
	}

	// Unlisted model falls back to the global model config
	cfg.Model.Name = "some-unknown-model"
	m = cfg.CurrentModel()
	if m.ID != "some-unknown-model" || m.DisplayName != "some-unknown-model" || m.MaxTokens != cfg.Model.MaxTokens || m.Temperature != cfg.Model.Temperature {
		t.Fatalf("expected fallback to global model config, got %+v", m)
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

func TestLoadAgentsReplacesDefaults(t *testing.T) {
	root := t.TempDir()
	agentsData := []AgentDef{
		{Name: "default", Prompt: "custom default prompt"},
		{Name: "poet", Description: "writes poems", Prompt: "You are a poet."},
		{Name: "", Prompt: "dropped, empty name"},
		{Name: "broken", Prompt: "  "},
	}
	data, _ := json.MarshalIndent(agentsData, "", "  ")
	agentsPath := filepath.Join(root, "agents.json")
	os.WriteFile(agentsPath, append(data, '\n'), 0o644)

	cfg := Default()
	if err := loadAgents(&cfg, agentsPath); err != nil {
		t.Fatalf("loadAgents returned error: %v", err)
	}
	// User list replaces defaults; unusable entries are dropped.
	if len(cfg.AgentDefs) != 2 {
		t.Fatalf("expected 2 usable agents, got %d: %v", len(cfg.AgentDefs), cfg.AgentDefs)
	}
	if cfg.AgentDefs[1].Name != "poet" {
		t.Fatalf("expected poet agent, got %+v", cfg.AgentDefs[1])
	}

	// Active persona resolves from the loaded list
	cfg.Agent.Name = "poet"
	if got := cfg.AgentPrompt(); got != "You are a poet." {
		t.Fatalf("expected poet prompt, got %q", got)
	}
	if !cfg.SetAgent("default") || cfg.AgentPrompt() != "custom default prompt" {
		t.Fatalf("expected SetAgent(default) to switch prompt, got %q", cfg.AgentPrompt())
	}
	if cfg.SetAgent("missing") {
		t.Fatal("expected SetAgent(missing) to return false")
	}
	// Unknown active name falls back to the built-in default prompt
	cfg.Agent.Name = "ghost"
	if got := cfg.AgentPrompt(); got != DefaultSystemPrompt {
		t.Fatalf("expected fallback to DefaultSystemPrompt, got %q", got)
	}
}

func TestLoadAgentsCorruptFileOverwritten(t *testing.T) {
	root := t.TempDir()
	agentsPath := filepath.Join(root, "agents.json")
	os.WriteFile(agentsPath, []byte("{not json"), 0o644)

	cfg := Default()
	if err := loadAgents(&cfg, agentsPath); err != nil {
		t.Fatalf("loadAgents returned error: %v", err)
	}
	if len(cfg.AgentDefs) != len(defaultAgents()) {
		t.Fatalf("expected defaults after corrupt file, got %v", cfg.AgentDefs)
	}
	var rewritten []AgentDef
	data, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatalf("read rewritten agents: %v", err)
	}
	if err := json.Unmarshal(data, &rewritten); err != nil {
		t.Fatalf("rewritten agents not valid JSON: %v", err)
	}
	if len(rewritten) != len(defaultAgents()) {
		t.Fatalf("unexpected rewritten agents: %v", rewritten)
	}
}

func TestAgentSwitchPersistsInMainConfig(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	cfg := Default()
	cfg.configPath = configPath

	if err := cfg.SaveConfigToDisk(); err != nil {
		t.Fatalf("SaveConfigToDisk: %v", err)
	}
	loaded, err := Load(configPath, Overrides{Workdir: root})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !loaded.SetAgent("reviewer") {
		t.Fatal("expected reviewer agent to exist")
	}
	if err := loaded.SaveConfigToDisk(); err != nil {
		t.Fatalf("save after switch: %v", err)
	}
	reloaded, err := Load(configPath, Overrides{Workdir: root})
	if err != nil {
		t.Fatalf("second Load: %v", err)
	}
	if reloaded.Agent.Name != "reviewer" {
		t.Fatalf("expected agent=reviewer persisted, got %q", reloaded.Agent.Name)
	}
	if got := reloaded.AgentPrompt(); !strings.Contains(got, "code reviewer") {
		t.Fatalf("expected reviewer prompt after reload, got %q", got)
	}
}

func TestLoadMCPMergesUserAndProject(t *testing.T) {
	root := t.TempDir()
	userData := `{"mcpServers":{"shared":{"command":"user-cmd"},"user-only":{"url":"https://example.com/mcp"}}}`
	userPath := filepath.Join(root, "user-mcp.json")
	if err := os.WriteFile(userPath, []byte(userData), 0o644); err != nil {
		t.Fatal(err)
	}
	projectDir := filepath.Join(root, "project", ".tinycode")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Project overrides "shared" and adds "project-only"; bare format (no wrapper).
	projectData := `{"shared":{"command":"project-cmd","args":["--fast"]},"project-only":{"command":"p"},"bad-name ":{"command":"x"}}`
	if err := os.WriteFile(filepath.Join(projectDir, "mcp.json"), []byte(projectData), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := Default()
	cfg.Workspace.Root = filepath.Join(root, "project")
	if err := cfg.loadMCP(userPath); err != nil {
		t.Fatalf("loadMCP: %v", err)
	}
	if len(cfg.MCPServers) != 4 {
		t.Fatalf("servers = %d, want 4: %v", len(cfg.MCPServers), cfg.MCPServers)
	}
	if got := cfg.MCPServers["shared"].Command; got != "project-cmd" {
		t.Errorf("shared command = %q, want project override", got)
	}
	if args := cfg.MCPServers["shared"].Args; len(args) != 1 || args[0] != "--fast" {
		t.Errorf("shared args = %v", args)
	}
	if cfg.MCPServers["user-only"].URL == "" {
		t.Error("user-only server missing")
	}
	if cfg.MCPServers["project-only"].Command == "" {
		t.Error("project-only server missing")
	}
}

func TestLoadMCPSkipsMissingAndMalformed(t *testing.T) {
	root := t.TempDir()
	cfg := Default()
	cfg.Workspace.Root = root
	// Missing files on both levels: no error, empty map.
	if err := cfg.loadMCP(filepath.Join(root, "nope.json")); err != nil {
		t.Fatalf("loadMCP with missing files: %v", err)
	}
	if len(cfg.MCPServers) != 0 {
		t.Fatalf("servers = %v, want empty", cfg.MCPServers)
	}

	// Malformed files are ignored rather than failing startup.
	if err := os.WriteFile(filepath.Join(root, "bad.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.loadMCP(filepath.Join(root, "bad.json")); err != nil {
		t.Fatalf("loadMCP with malformed file: %v", err)
	}
}

func TestMCPServerConfigTimeoutDefault(t *testing.T) {
	if got := (MCPServerConfig{}).CallTimeout(); got != 30 {
		t.Errorf("default timeout = %d, want 30", got)
	}
	if got := (MCPServerConfig{TimeoutSeconds: 5}).CallTimeout(); got != 5 {
		t.Errorf("timeout = %d, want 5", got)
	}
}
