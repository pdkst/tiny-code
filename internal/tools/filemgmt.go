package tools

import (
	"context"
)

// --- mkdir tool ---
type MkdirTool struct {
	files *FileTool
}

func (t *MkdirTool) Name() string { return "mkdir" }
func (t *MkdirTool) Description() string {
	return "Create a directory (including parent directories) inside the workspace"
}
func (t *MkdirTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"path": {Type: "string", Description: "Directory path to create"},
		},
		Required: []string{"path"},
	}
}
func (t *MkdirTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	if err := t.files.Mkdir(input["path"]); err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	return ToolResult{Output: "created " + input["path"]}, nil
}

// --- move tool ---
type MoveTool struct {
	files *FileTool
}

func (t *MoveTool) Name() string { return "move" }
func (t *MoveTool) Description() string {
	return "Move or rename a file or directory within the workspace. Fails if the destination already exists."
}
func (t *MoveTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"src": {Type: "string", Description: "Source path"},
			"dst": {Type: "string", Description: "Destination path"},
		},
		Required: []string{"src", "dst"},
	}
}
func (t *MoveTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	if err := t.files.Move(input["src"], input["dst"]); err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	return ToolResult{Output: input["src"] + " -> " + input["dst"]}, nil
}

// --- delete tool ---
type DeleteTool struct {
	files *FileTool
}

func (t *DeleteTool) Name() string { return "delete" }
func (t *DeleteTool) Description() string {
	return "Delete a single file inside the workspace. Directories are refused (use run_shell for those)."
}
func (t *DeleteTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"path": {Type: "string", Description: "File path to delete"},
		},
		Required: []string{"path"},
	}
}
func (t *DeleteTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	if err := t.files.Delete(input["path"]); err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	return ToolResult{Output: "deleted " + input["path"]}, nil
}
