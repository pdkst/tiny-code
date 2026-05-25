package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"tiny-code/internal/agent"
	"tiny-code/internal/config"
	"tiny-code/internal/llm"
	"tiny-code/internal/logger"
	"tiny-code/internal/safety"
	"tiny-code/internal/session"
	"tiny-code/internal/tools"
)

type Runtime struct {
	Config  *config.Config
	Logger  *logger.Logger
	Session *session.State
	Store   *session.Store
	Manager *session.Manager
	Agent   *agent.Agent
	Files   *tools.FileTool
	Shell   *tools.ShellTool
	Checker *safety.Checker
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
	registry := tools.NewRegistry(files, shell, subAgent)
	client, err := llm.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	store := session.NewStore(cfg.Workspace.Root)
	manager := session.NewManager(cfg.Workspace.Root)
	state := session.NewState(string(checker.Mode), cfg.Model.Name, cfg.Workspace.Root)
	ag := agent.New(agent.Dependencies{Client: client, Files: files, Shell: shell, SubAgent: subAgent, Registry: registry, Logger: logr})
	logr.Infof("runtime bootstrapped provider=%s model=%s workspace=%s", cfg.Provider.Type, cfg.Model.Name, cfg.Workspace.Root)
	_ = ctx
	return &Runtime{Config: cfg, Logger: logr, Session: state, Store: store, Manager: manager, Agent: ag, Files: files, Shell: shell, Checker: checker}, nil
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