package tools

import (
	"context"
	"strings"
)

// --- list_files tool ---
type ListFilesTool struct {
	files *FileTool
}

func (t *ListFilesTool) Name() string { return "list_files" }
func (t *ListFilesTool) Description() string {
	return "List files and directories in the given path within the workspace"
}
func (t *ListFilesTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"path": {Type: "string", Description: "Directory path to list (defaults to workspace root)"},
		},
		Required: []string{},
	}
}
func (t *ListFilesTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	path := input["path"]
	if path == "" {
		path = t.files.Workspace()
	}
	entries, err := t.files.ListFiles(path)
	if err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	return ToolResult{Output: strings.Join(entries, "\n")}, nil
}
