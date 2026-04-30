package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadWritesDefaultAndAppliesOverrides(t *testing.T) {
	t.Setenv("TINY_CODE_MODEL", "env-model")
	root := t.TempDir()
	configPath := filepath.Join(root, "configs", "config.json")

	cfg, err := Load(configPath, Overrides{Workdir: root, Mode: "write"})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	if cfg.Model.Name != "env-model" {
		t.Fatalf("expected env override model, got %q", cfg.Model.Name)
	}
	if cfg.Mode != "write" {
		t.Fatalf("expected mode override, got %q", cfg.Mode)
	}
	if cfg.Workspace.Root != root {
		t.Fatalf("expected workspace root %q, got %q", root, cfg.Workspace.Root)
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("expected config file to be created: %v", err)
	}
}
