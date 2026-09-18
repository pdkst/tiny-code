package slash

import (
	"path/filepath"
	"strings"

	"tiny-code/internal/agentsmd"
)

// MemoryCommand inspects the AGENTS.md files loaded into the system prompt.
// /memory shows paths and content; /memory open opens the project file in $EDITOR.
type MemoryCommand struct{}

func (c *MemoryCommand) Name() string        { return "/memory" }
func (c *MemoryCommand) Usage() string       { return "/memory [open]" }
func (c *MemoryCommand) Description() string { return "查看/编辑 AGENTS.md 工作区指令" }
func (c *MemoryCommand) Aliases() []string   { return nil }
func (c *MemoryCommand) Match(input string) bool {
	return matchName(input, "/memory")
}

func (c *MemoryCommand) Handle(input string) Result {
	trimmed := strings.TrimSpace(input)
	if trimmed == "/memory open" || trimmed == "/memory edit" {
		path := filepath.Join(workspaceProvider(), agentsmd.FileName)
		return Result{Handled: true, Action: ActionEditMemory, Data: path}
	}
	return Result{Handled: true, Output: agentsmd.Status(workspaceProvider())}
}

func (c *MemoryCommand) Complete(input string) []Suggestion {
	trimmed := strings.TrimSpace(input)
	// Exact "/memory" completes to nothing so Enter runs the plain command;
	// after a space, offer the open subcommand.
	if trimmed == "/memory" {
		return nil
	}
	if !strings.HasPrefix(trimmed, "/memory ") {
		return nil
	}
	prefix := strings.TrimSpace(strings.TrimPrefix(trimmed, "/memory "))
	if prefix == "" || strings.HasPrefix("open", prefix) {
		return []Suggestion{{Value: "/memory open", Display: "/memory open", Description: "用 $EDITOR 打开 AGENTS.md"}}
	}
	return nil
}

func (c *MemoryCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
