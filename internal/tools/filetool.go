package tools

import "context"

// --- read_file tool ---
type ReadFileTool struct {
	files *FileTool
}

func (t *ReadFileTool) Name() string { return "read_file" }
func (t *ReadFileTool) Description() string {
	return "Read the contents of a file at the given path"
}
func (t *ReadFileTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"path": {Type: "string", Description: "Path to the file to read"},
		},
		Required: []string{"path"},
	}
}
func (t *ReadFileTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	content, err := t.files.ReadFile(input["path"])
	if err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	return ToolResult{Output: content}, nil
}

// --- write_file tool ---
type WriteFileTool struct {
	files *FileTool
}

func (t *WriteFileTool) Name() string { return "write_file" }
func (t *WriteFileTool) Description() string {
	return "Write content to a file. Creates a diff preview for user confirmation before applying."
}
func (t *WriteFileTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"path":    {Type: "string", Description: "Path to the file to write"},
			"content": {Type: "string", Description: "Content to write to the file"},
		},
		Required: []string{"path", "content"},
	}
}
func (t *WriteFileTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	preview, isNew, err := t.files.PreviewWrite(input["path"], input["content"])
	if err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	return ToolResult{
		Output:  preview.Diff,
		Pending: &PendingWrite{Path: input["path"], Content: input["content"], Diff: preview.Diff, IsNew: isNew},
	}, nil
}

// --- edit_file tool ---
type EditFileTool struct {
	files *FileTool
}

func (t *EditFileTool) Name() string { return "edit_file" }
func (t *EditFileTool) Description() string {
	return "Edit a file by replacing old text with new text. Creates a diff preview for user confirmation."
}
func (t *EditFileTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"path":     {Type: "string", Description: "Path to the file to edit"},
			"old_text": {Type: "string", Description: "Text to find and replace"},
			"new_text": {Type: "string", Description: "Replacement text"},
		},
		Required: []string{"path", "old_text", "new_text"},
	}
}
func (t *EditFileTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	preview, updated, err := t.files.PreviewEdit(input["path"], input["old_text"], input["new_text"])
	if err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	return ToolResult{
		Output:  preview.Diff,
		Pending: &PendingWrite{Path: input["path"], Content: updated, Diff: preview.Diff},
	}, nil
}