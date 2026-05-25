package tools

import (
	"context"
	"strings"
)

// --- run_shell tool ---
type RunShellTool struct {
	shell *ShellTool
}

func (t *RunShellTool) Name() string { return "run_shell" }
func (t *RunShellTool) Description() string {
	return "Execute a shell command in the workspace directory"
}
func (t *RunShellTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"command": {Type: "string", Description: "Shell command to execute"},
		},
		Required: []string{"command"},
	}
}
func (t *RunShellTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	result, err := t.shell.Run(ctx, input["command"])
	output := ""
	if result != nil {
		output = strings.TrimSpace(result.Stdout + "\n" + result.Stderr)
	}
	if err != nil {
		if output == "" {
			output = err.Error()
		}
		return ToolResult{Output: output, Failed: true}, nil
	}
	return ToolResult{Output: output}, nil
}