package tools

import (
	"context"
	"strings"
)

// AgentTypeInfo is one selectable subagent_type as surfaced in the sub_agent
// tool description; app.go feeds it from the live agent pool.
type AgentTypeInfo struct {
	Name        string
	Description string
}

// --- sub_agent tool ---
type SubAgentTool2 struct {
	sub *SubAgentTool
	// TypesFunc returns the current subagent_type catalog so the tool
	// description always matches the live agent pool. nil = default only.
	TypesFunc func() []AgentTypeInfo
}

func (t *SubAgentTool2) Name() string { return "sub_agent" }

// baseSubAgentDescription documents the shared dispatch semantics; the type
// catalog is appended dynamically.
const baseSubAgentDescription = "Delegate a task to a sub-agent that works in an isolated context and returns a findings report. By default the task runs in the background: the call returns a task id immediately so the main flow can continue (e.g. dispatch more sub-agents in parallel) — collect the report afterwards with task_output. Set run_in_background to 'false' to block until the report is ready. Pick subagent_type matching the task: the type decides the sub-agent's persona, toolset and model"

func (t *SubAgentTool2) Description() string {
	types := " (omit subagent_type for the general-purpose default)"
	if t.TypesFunc != nil {
		if catalog := t.TypesFunc(); len(catalog) > 0 {
			var b strings.Builder
			b.WriteString(baseSubAgentDescription + ". Available subagent_type values:")
			for _, info := range catalog {
				b.WriteString("\n- " + info.Name)
				if info.Description != "" {
					b.WriteString(": " + info.Description)
				}
			}
			b.WriteString("\nOmit subagent_type for the general-purpose default.")
			return strings.TrimRight(b.String(), "\n")
		}
	}
	return baseSubAgentDescription + types
}

func (t *SubAgentTool2) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"task":              {Type: "string", Description: "Description of the task to delegate"},
			"subagent_type":     {Type: "string", Description: "Which agent definition runs the task (see description for the catalog); omit for the general-purpose default"},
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
	agentType := strings.TrimSpace(input["subagent_type"])
	// Background dispatch is the default; only an explicit 'false' blocks.
	if input["run_in_background"] != "false" && t.sub.StartBackground != nil {
		id, err := t.sub.StartBackground(ctx, task, agentType)
		if err != nil {
			return ToolResult{Output: "error: " + err.Error(), Failed: true}, nil
		}
		return ToolResult{Output: "sub-agent " + id + " dispatched in background. Keep working (more dispatches, other tools) and fetch the report with task_output (task_id: \"" + id + "\"); it also waits when task_id is omitted."}, nil
	}
	result, err := t.sub.RunType(ctx, task, agentType)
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
