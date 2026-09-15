package tools

import "context"

// --- sub_agent tool ---
type SubAgentTool2 struct {
	sub *SubAgentTool
}

func (t *SubAgentTool2) Name() string { return "sub_agent" }
func (t *SubAgentTool2) Description() string {
	return "Delegate a task to a sub-agent that works in an isolated context with read-only tools (list files, read file, search text, allowlisted shell) and returns a findings report. By default the task runs in the background: the call returns a task id immediately so the main flow can continue (e.g. dispatch more sub-agents in parallel) — collect the report afterwards with task_output. Set run_in_background to 'false' to block until the report is ready. Use it for focused investigation, e.g. locating code or gathering context"
}
func (t *SubAgentTool2) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"task":              {Type: "string", Description: "Description of the task to delegate"},
			"run_in_background": {Type: "string", Description: "'true' (default) returns a task id at once and keeps the report collectable via task_output; 'false' blocks until the sub-agent finishes"},
		},
		Required: []string{"task"},
	}
}
func (t *SubAgentTool2) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	task := input["task"]
	if task == "" {
		return ToolResult{Output: "error: missing task", Failed: true}, nil
	}
	// Background dispatch is the default; only an explicit 'false' blocks.
	if input["run_in_background"] != "false" && t.sub.StartBackground != nil {
		id, err := t.sub.StartBackground(ctx, task)
		if err != nil {
			return ToolResult{Output: "error: " + err.Error(), Failed: true}, nil
		}
		return ToolResult{Output: "sub-agent " + id + " dispatched in background. Keep working (more dispatches, other tools) and fetch the report with task_output (task_id: \"" + id + "\"); it also waits when task_id is omitted."}, nil
	}
	result, err := t.sub.Run(ctx, task)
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
