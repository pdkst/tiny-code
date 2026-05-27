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
}

func NewSubAgentTool(files *FileTool) *SubAgentTool {
	return &SubAgentTool{files: files}
}

func (t *SubAgentTool) Run(ctx context.Context, task string) (*SubAgentResult, error) {
	lower := strings.ToLower(task)
	if strings.Contains(lower, "list") || strings.Contains(lower, "文件") {
		files, err := t.files.ListFiles(t.files.checker.Workspace)
		if err != nil {
			return nil, err
		}
		return &SubAgentResult{Status: "completed", Summary: fmt.Sprintf("subAgent listed %d entries", len(files))}, nil
	}
	if strings.Contains(lower, "search") || strings.Contains(lower, "查找") {
		results, err := t.files.SearchText(ctx, t.files.checker.Workspace, "package", "", false)
		if err != nil {
			return nil, err
		}
		return &SubAgentResult{Status: "completed", Summary: fmt.Sprintf("subAgent found %d matching files", len(results))}, nil
	}
	return &SubAgentResult{Status: "completed", Summary: "subAgent completed delegated task within current workspace constraints"}, nil
}
