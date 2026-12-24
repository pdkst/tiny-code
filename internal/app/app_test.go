package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tinycode/internal/config"
	"tinycode/internal/memory"
	"tinycode/internal/skill"
)

// minimalConfig writes a config file pointing at the given workspace.
func minimalConfig(t *testing.T, workspace string) string {
	t.Helper()
	cfgJSON := `{
		"provider": {"type": "anthropic", "api_key": "test-key"},
		"model": {"name": "test-model"},
		"workspace": {"root": ` + quoteJSON(workspace) + `}
	}`
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func quoteJSON(s string) string {
	return "\"" + strings.ReplaceAll(strings.ReplaceAll(s, "\\", "\\\\"), "\"", "\\\"") + "\""
}

func TestBuildSystemPromptIncludesMemoryIndex(t *testing.T) {
	workspace := t.TempDir()
	cfg, err := config.Load(minimalConfig(t, workspace), config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}

	// The section renders even with zero entries so the model knows the
	// memory tool exists.
	prompt := buildSystemPrompt(cfg, func() []skill.Skill { return nil })
	if !strings.Contains(prompt, "## Memory") || !strings.Contains(prompt, "none yet") {
		t.Errorf("empty-memory prompt should explain the memory tool, got:\n%s", prompt)
	}

	// A saved entry is indexed by name and description.
	if _, err := memory.Save(workspace, "demo-fact", "验证条目", "project", "", "事实正文", false); err != nil {
		t.Fatal(err)
	}
	prompt = buildSystemPrompt(cfg, func() []skill.Skill { return nil })
	if !strings.Contains(prompt, "demo-fact: 验证条目") {
		t.Errorf("system prompt should index saved memories, got:\n%s", prompt)
	}
}

func TestBootstrapRegistersMemoryTool(t *testing.T) {
	workspace := t.TempDir()
	runtime, err := Bootstrap(t.Context(), minimalConfig(t, workspace), config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	// The memory tool is registered unconditionally, even with zero entries,
	// so the model can save the first fact.
	if _, ok := runtime.Registry.Get("memory"); !ok {
		t.Fatal("memory tool should be registered unconditionally")
	}
}
