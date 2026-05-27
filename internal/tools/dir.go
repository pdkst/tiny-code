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

// --- search_text tool ---
type SearchTextTool struct {
	files *FileTool
}

func (t *SearchTextTool) Name() string { return "search_text" }
func (t *SearchTextTool) Description() string {
	return "Search for text content in files within the workspace. Supports glob patterns for file filtering and regex for content matching."
}
func (t *SearchTextTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"needle": {Type: "string", Description: "Text or regex pattern to search for"},
			"root":   {Type: "string", Description: "Root directory to search in (defaults to workspace)"},
			"glob":   {Type: "string", Description: "Glob pattern to filter file names, e.g. '*.go', '*.py', '*.tsx'"},
			"regex":  {Type: "string", Description: "Set to 'true' to treat needle as a regex pattern instead of plain text"},
		},
		Required: []string{"needle"},
	}
}
func (t *SearchTextTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	root := input["root"]
	if root == "" {
		root = t.files.Workspace()
	}
	useRegex := input["regex"] == "true"
	results, err := t.files.SearchText(ctx, root, input["needle"], input["glob"], useRegex)
	if err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	return ToolResult{Output: strings.Join(results, "\n")}, nil
}