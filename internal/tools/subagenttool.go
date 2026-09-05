package tools

import "context"

// --- sub_agent tool ---
type SubAgentTool2 struct {
	sub *SubAgentTool
}

func (t *SubAgentTool2) Name() string { return "sub_agent" }
func (t *SubAgentTool2) Description() string {
	return "Delegate a task to a sub-agent that works in an isolated context with read-only tools (list files, read file, search text, allowlisted shell) and returns a findings report. Use it for focused investigation, e.g. locating code or gathering context"
}
func (t *SubAgentTool2) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"task": {Type: "string", Description: "Description of the task to delegate"},
		},
		Required: []string{"task"},
	}
}
func (t *SubAgentTool2) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	result, err := t.sub.Run(ctx, input["task"])
	output := ""
	if result != nil {
		output = result.Summary
	}
	if err != nil {
		if output == "" {
			output = err.Error()
		}
		return ToolResult{Output: output, Failed: true}, nil
	}
	return ToolResult{Output: output}, nil
}
