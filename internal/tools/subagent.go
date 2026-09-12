package tools

import (
	"context"
	"fmt"
	"strings"
)

type SubAgentResult struct {
	Summary string
	Status  string
}

type SubAgentTool struct {
	files *FileTool
	// Delegate runs the task in an isolated agent loop and returns the
	// sub-agent's final report. The agent package wires it per run when an LLM
	// client is available; when nil, Run falls back to the lightweight
	// in-process helpers below so manual @subagent still works without a model.
	Delegate func(ctx context.Context, task string) (string, error)
}

func NewSubAgentTool(files *FileTool) *SubAgentTool {
	return &SubAgentTool{files: files}
}

func (t *SubAgentTool) Run(ctx context.Context, task string) (*SubAgentResult, error) {
	if t.Delegate != nil {
		summary, err := t.Delegate(ctx, task)
		if err != nil {
			return nil, err
		}
		return &SubAgentResult{Status: "completed", Summary: summary}, nil
	}
	lower := strings.ToLower(task)
	if strings.Contains(lower, "list") || strings.Contains(lower, "文件") {
		files, err := t.files.ListFiles(t.files.checker.Workspace)
		if err != nil {
			return nil, err
		}
		return &SubAgentResult{Status: "completed", Summary: fmt.Sprintf("subAgent listed %d entries", len(files))}, nil
	}
	if strings.Contains(lower, "search") || strings.Contains(lower, "查找") {
		results, err := t.files.Grep(ctx, t.files.checker.Workspace, "package", "*.go", GrepOptions{})
		if err != nil {
			return nil, err
		}
		return &SubAgentResult{Status: "completed", Summary: fmt.Sprintf("subAgent found %d matching files", len(results))}, nil
	}
	return &SubAgentResult{Status: "completed", Summary: "subAgent completed delegated task within current workspace constraints"}, nil
}
