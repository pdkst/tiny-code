package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"tinycode/internal/agent"
	"tinycode/internal/agentsmd"
	"tinycode/internal/config"
	"tinycode/internal/llm"
	"tinycode/internal/logger"
	"tinycode/internal/mcp"
	"tinycode/internal/memory"
	"tinycode/internal/safety"
	"tinycode/internal/session"
	"tinycode/internal/skill"
	"tinycode/internal/slash"
	"tinycode/internal/tools"
)

type Runtime struct {
	Config  *config.Config
	Logger  *logger.Logger
	Session *session.State
	Store   *session.Store
	Manager *session.Manager
	Agent   *agent.Agent
	// Registry exposes the live tool registry for inspection and tests.
	Registry *tools.Registry
	Files    *tools.FileTool
	Shell    *tools.ShellTool
	Checker  *safety.Checker
	MCP      *mcp.Manager
	Todos    *tools.TodoStore
	// Skills re-discovers skills live so /skill and the agent see fresh data.
	Skills func() []skill.Skill
	// Memories re-scans memory entries live so the system prompt and
	// /memories pick up saved/deleted entries without a restart.
	Memories func() []memory.Memory
}

// Close releases runtime resources (MCP connections). Safe to call twice.
func (r *Runtime) Close() {
	if r.MCP != nil {
		r.MCP.Close()
	}
}

func Bootstrap(ctx context.Context, configPath string, overrides config.Overrides) (*Runtime, error) {
	cfg, err := config.Load(configPath, overrides)
	if err != nil {
		return nil, err
	}
	if err := ensureRuntimeDirs(cfg.Workspace.Root); err != nil {
		return nil, err
	}
	logr, err := logger.New(cfg.Workspace.Root, false)
	if err != nil {
		return nil, err
	}
	checker := safety.NewChecker(cfg.Workspace.Root, cfg.Mode, cfg.Shell.Allowlist, cfg.Shell.Denylist)
	files := tools.NewFileTool(checker)
	shell := tools.NewShellTool(checker, cfg.Shell.TimeoutSeconds)
	subAgent := tools.NewSubAgentTool(files)
	todos := &tools.TodoStore{}
	registry := tools.NewRegistry(files, shell, subAgent, todos)
	client, err := llm.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	store := session.NewStore(cfg.Workspace.Root)
	manager := session.NewManager(cfg.Workspace.Root)
	state := session.NewState(string(checker.Mode), cfg.Model.Name, cfg.Workspace.Root)

	// Skills: live discovery feeds the skill tool, the system prompt and /skill.
	skills := func() []skill.Skill { return skill.Discover(cfg.Workspace.Root) }
	if len(skills()) > 0 {
		registry.AddTool(&tools.SkillTool{Workspace: cfg.Workspace.Root, Skills: skills})
	}

	// Memory: always registered (even with zero entries) so the model knows
	// it can save the first fact; the system prompt indexes what exists.
	memories := func() []memory.Memory { return memory.Discover(cfg.Workspace.Root) }
	registry.AddTool(&tools.MemoryTool{Workspace: cfg.Workspace.Root})

	// MCP: connect configured servers; failures are per-server and non-fatal.
	mcpManager := mcp.NewManager(cfg.MCPServers, logr)
	mcpManager.Start(ctx)
	syncMCPTools(registry, mcpManager)
	wireSlashProviders(cfg, mcpManager, registry, skills)
	slash.SetWorkspaceProvider(func() string { return cfg.Workspace.Root })
	// 自定义提示词命令（.tinycode/commands/*.md，项目覆盖用户），启动扫描。
	slash.LoadCustomCommands(cfg.Workspace.Root)
	slash.SetTodosProvider(func() []slash.TodoEntry {
		entries := make([]slash.TodoEntry, 0)
		for _, it := range todos.Items() {
			entries = append(entries, slash.TodoEntry{Content: it.Content, Status: it.Status})
		}
		return entries
	})
	slash.SetRuntimeInfoProvider(func() slash.RuntimeInfo {
		info := slash.RuntimeInfo{
			Provider:  cfg.Provider.Type,
			Model:     state.Model,
			Agent:     cfg.Agent.Name,
			Mode:      state.Mode,
			Workspace: cfg.Workspace.Root,
			Messages:  len(state.Messages),
			TokensIn:  state.UsageIn,
			TokensOut: state.UsageOut,
			Requests:  state.Requests,
			Skills:    len(skills()),
		}
		for _, it := range todos.Items() {
			info.TodoTotal++
			if it.Status == "completed" {
				info.TodoDone++
			}
		}
		for _, st := range mcpManager.Status() {
			info.MCPTotal++
			if st.State == "connected" {
				info.MCPHealthy++
			}
		}
		return info
	})

	currentModel := cfg.CurrentModel()
	// sub_agent 的 subagent_type 目录随 agent 池（agents.json + agents/*.md）
	// 实时刷新，定义改动即时生效。
	if subTool, ok := registry.Get("sub_agent"); ok {
		if typed, isTyped := subTool.(*tools.SubAgentTool2); isTyped {
			typed.TypesFunc = func() []tools.AgentTypeInfo {
				defs := cfg.AgentList()
				infos := make([]tools.AgentTypeInfo, 0, len(defs))
				for _, def := range defs {
					infos = append(infos, tools.AgentTypeInfo{Name: def.Name, Description: def.Description})
				}
				return infos
			}
		}
	}
	ag := agent.New(agent.Dependencies{
		Client:    client,
		Files:     files,
		Shell:     shell,
		SubAgent:  subAgent,
		Registry:  registry,
		Logger:    logr,
		AgentDefs: func() []config.AgentDef { return cfg.AgentList() },
		SystemPrompt: func() string {
			return buildSystemPrompt(cfg, skills)
		},
		MaxTokens:   currentModel.MaxTokens,
		Temperature: currentModel.Temperature,
	})
	logr.Infof("runtime bootstrapped provider=%s model=%s workspace=%s skills=%d mcp_servers=%d",
		cfg.Provider.Type, cfg.Model.Name, cfg.Workspace.Root, len(skills()), len(mcpManager.Status()))
	_ = ctx
	return &Runtime{Config: cfg, Logger: logr, Session: state, Store: store, Manager: manager, Agent: ag, Registry: registry, Files: files, Shell: shell, Checker: checker, MCP: mcpManager, Todos: todos, Skills: skills, Memories: memories}, nil
}

// syncMCPTools registers one adapter per discovered MCP tool plus the shared
// resource/prompt tools, and returns a refresh func that re-syncs after
// /mcp refresh (tools removed server-side are dropped from the registry).
func syncMCPTools(registry *tools.Registry, mcpManager *mcp.Manager) func() {
	registered := map[string]bool{}
	sync := func() {
		want := map[string]bool{}
		additions := make([]tools.Tool, 0, 8)
		for _, entry := range mcpManager.Tools() {
			adapter := &tools.MCPTool{Manager: mcpManager, Server: entry.Server, Tool: entry.Tool}
			want[adapter.Name()] = true
			additions = append(additions, adapter)
		}
		if mcpManager.HasResources() {
			want[(&tools.MCPResourceTool{Manager: mcpManager}).Name()] = true
			additions = append(additions, &tools.MCPResourceTool{Manager: mcpManager})
		}
		if mcpManager.HasPrompts() {
			want[(&tools.MCPPromptTool{Manager: mcpManager}).Name()] = true
			additions = append(additions, &tools.MCPPromptTool{Manager: mcpManager})
		}
		for name := range registered {
			if !want[name] {
				registry.Remove(name)
				delete(registered, name)
			}
		}
		for _, t := range additions {
			registry.AddTool(t)
			registered[t.Name()] = true
		}
	}
	sync()
	return sync
}

// wireSlashProviders gives /skill and /mcp access to live runtime state.
func wireSlashProviders(cfg *config.Config, mcpManager *mcp.Manager, registry *tools.Registry, skills func() []skill.Skill) {
	slash.SetSkillProvider(func() []slash.SkillEntry {
		entries := make([]slash.SkillEntry, 0)
		for _, s := range skills() {
			entries = append(entries, slash.SkillEntry{Name: s.Name, Description: s.Description, Source: s.Source, Path: s.Path})
		}
		return entries
	})
	slash.SetMCPProvider(slash.MCPProvider{
		Status: func() []slash.MCPServerInfo {
			infos := make([]slash.MCPServerInfo, 0)
			for _, st := range mcpManager.Status() {
				info := slash.MCPServerInfo{Name: st.Name, State: st.State, Error: st.Error, ServerInfo: st.ServerInfo, ToolsStale: st.ToolsStale}
				for _, entry := range mcpManager.Tools() {
					if entry.Server != st.Name {
						continue
					}
					info.Tools = append(info.Tools, (&tools.MCPTool{Server: st.Name, Tool: entry.Tool}).Name())
				}
				info.Resources = catalogResources(mcpManager, st.Name)
				info.Prompts = catalogPrompts(mcpManager, st.Name)
				infos = append(infos, info)
			}
			return infos
		},
		Reconnect: func(name string) error {
			if err := mcpManager.Reconnect(context.Background(), name); err != nil {
				return err
			}
			resyncMCPTools(registry, mcpManager)
			return nil
		},
		Refresh: func() error {
			if err := mcpManager.Refresh(context.Background()); err != nil {
				return err
			}
			resyncMCPTools(registry, mcpManager)
			return nil
		},
	})
}

// resyncMCPTools rebuilds the registry entries from the manager's catalog.
func resyncMCPTools(registry *tools.Registry, mcpManager *mcp.Manager) {
	if registry == nil {
		return
	}
	stale := make([]string, 0)
	for _, t := range registry.All() {
		if len(t.Name()) > 5 && (t.Name()[:5] == "mcp__" || t.Name() == "mcp_read_resource" || t.Name() == "mcp_get_prompt") {
			stale = append(stale, t.Name())
		}
	}
	registry.Remove(stale...)
	for _, entry := range mcpManager.Tools() {
		registry.AddTool(&tools.MCPTool{Manager: mcpManager, Server: entry.Server, Tool: entry.Tool})
	}
	if mcpManager.HasResources() {
		registry.AddTool(&tools.MCPResourceTool{Manager: mcpManager})
	}
	if mcpManager.HasPrompts() {
		registry.AddTool(&tools.MCPPromptTool{Manager: mcpManager})
	}
}

func catalogResources(mcpManager *mcp.Manager, server string) []string {
	return mcpManager.CatalogResources(server)
}

func catalogPrompts(mcpManager *mcp.Manager, server string) []string {
	return mcpManager.CatalogPrompts(server)
}

// buildSystemPrompt assembles the per-round system prompt: the active agent
// persona plus the workspace instructions (AGENTS.md), skill listing, memory
// index and sub-agent type catalog. Every section is re-read on each call so
// file edits take effect without a restart. Extracted as a named function so
// tests can assert the sections without a full Bootstrap.
func buildSystemPrompt(cfg *config.Config, skills func() []skill.Skill) string {
	prompt := cfg.AgentPrompt()
	// Workspace instructions (AGENTS.md) are re-read per round so
	// edits and /init take effect without a restart.
	if section := agentsmd.Section(cfg.Workspace.Root); section != "" {
		prompt = prompt + "\n\n" + section
	}
	if section := skill.PromptSection(skills()); section != "" {
		prompt = prompt + "\n\n" + section
	}
	// Memory index is re-read per round, so saves and deletes take
	// effect without a restart.
	if section := memory.PromptSection(cfg.Workspace.Root); section != "" {
		prompt = prompt + "\n\n" + section
	}
	if section := agentTypesSection(cfg.AgentList()); section != "" {
		prompt = prompt + "\n\n" + section
	}
	return prompt
}

// agentTypesSection renders the system-prompt appendix listing the sub_agent
// subagent_type catalog, so the model picks a fitting type when delegating.
// Returns "" when the pool is empty.
func agentTypesSection(defs []config.AgentDef) string {
	if len(defs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Sub-agent types\nThe sub_agent tool takes a subagent_type parameter; pick the type matching the task (omit it for the general-purpose default):\n")
	for _, def := range defs {
		b.WriteString("- " + def.Name)
		if def.Description != "" {
			b.WriteString(": " + def.Description)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func ensureRuntimeDirs(root string) error {
	dirs := []string{
		filepath.Join(root, ".tinycode", "history"),
		filepath.Join(root, ".tinycode", "logs"),
		filepath.Join(root, ".tinycode", "cache"),
		filepath.Join(root, ".tinycode", "state"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create runtime dir %s: %w", dir, err)
		}
	}
	return nil
}
