package tools

import (
	"context"
	"fmt"
	"strings"

	"tinycode/internal/memory"
)

// MemoryTool gives the model persistent, cross-session memory. One tool with
// an action parameter covers the whole lifecycle (list/read/search/save/
// delete); entries live under ~/.tinycode/memory (user scope) and
// <workspace>/.tinycode/memory (project scope), indexed in the system prompt
// by memory.PromptSection.
type MemoryTool struct {
	Workspace string
}

func (t *MemoryTool) Name() string { return "memory" }

func (t *MemoryTool) Description() string {
	return "Persist durable facts across sessions (user preferences, feedback, project constraints, useful references). " +
		"Call action=save when the user states a lasting preference, corrects your approach, or shares a non-obvious fact worth remembering beyond this session — one focused fact per entry. " +
		"Load a full entry with action=read before relying on its summary from the system prompt. " +
		"Entries are plain markdown files; users can inspect them with /memories."
}

func (t *MemoryTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"action":      {Type: "string", Description: "list | read | search | save | delete", Enum: []string{"list", "read", "search", "save", "delete"}},
			"name":        {Type: "string", Description: "Memory slug (lowercase letters, digits, dashes) for read/save/delete"},
			"query":       {Type: "string", Description: "Case-insensitive substring to search name/description/body (action=search)"},
			"content":     {Type: "string", Description: "The fact to store, markdown (action=save)"},
			"description": {Type: "string", Description: "One-line summary used by the index (action=save)"},
			"type":        {Type: "string", Description: "user | feedback | project | reference (action=save, optional)"},
			"scope":       {Type: "string", Description: "project (default, workspace memories) or user (home memories) (action=save)"},
			"overwrite":   {Type: "string", Description: "\"true\" to replace an existing entry (action=save)"},
		},
		Required: []string{"action"},
	}
}

func (t *MemoryTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	action := strings.TrimSpace(input["action"])
	switch action {
	case "list":
		return t.list(), nil
	case "read":
		return t.read(input["name"]), nil
	case "search":
		return t.search(input["query"]), nil
	case "save":
		return t.save(input), nil
	case "delete":
		return t.delete(input["name"]), nil
	default:
		return ToolResult{Output: "error: unknown action " + quote(action) + " — use list, read, search, save or delete", Failed: true}, nil
	}
}

func (t *MemoryTool) list() ToolResult {
	memories := memory.Discover(t.Workspace)
	if len(memories) == 0 {
		return ToolResult{Output: "no memories stored yet — save the first one with action=save"}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d memories:\n", len(memories))
	for _, m := range memories {
		b.WriteString("- " + m.Name)
		if m.Type != "" {
			b.WriteString(" [" + m.Type + "]")
		}
		if m.Description != "" {
			b.WriteString(": " + m.Description)
		}
		b.WriteString("\n")
	}
	return ToolResult{Output: strings.TrimRight(b.String(), "\n")}
}

func (t *MemoryTool) read(name string) ToolResult {
	m, ok := memory.Find(t.Workspace, name)
	if !ok {
		return t.unknown(name)
	}
	var b strings.Builder
	b.WriteString("# " + m.Name)
	if m.Type != "" {
		b.WriteString(" [" + m.Type + "]")
	}
	b.WriteString("\n" + m.Body)
	return ToolResult{Output: strings.TrimRight(b.String(), "\n")}
}

func (t *MemoryTool) search(query string) ToolResult {
	hits := memory.Search(t.Workspace, query)
	if len(hits) == 0 {
		return ToolResult{Output: "no memories match " + quote(query)}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d matches:\n", len(hits))
	for _, m := range hits {
		b.WriteString("- " + m.Name)
		if m.Description != "" {
			b.WriteString(": " + m.Description)
		}
		b.WriteString("\n")
	}
	return ToolResult{Output: strings.TrimRight(b.String(), "\n")}
}

func (t *MemoryTool) save(input map[string]string) ToolResult {
	path, err := memory.Save(
		t.Workspace,
		input["name"],
		strings.TrimSpace(input["description"]),
		strings.TrimSpace(input["type"]),
		input["scope"],
		input["content"],
		isTrue(input["overwrite"]),
	)
	if err != nil {
		return ToolResult{Output: "error: " + err.Error(), Failed: true}
	}
	return ToolResult{Output: "saved memory to " + path}
}

func (t *MemoryTool) delete(name string) ToolResult {
	if err := memory.Delete(t.Workspace, name); err != nil {
		return ToolResult{Output: "error: " + err.Error(), Failed: true}
	}
	return ToolResult{Output: "deleted memory " + name}
}

// unknown reports a missing name with the current catalog, mirroring the
// skill tool's error style so the model can self-correct in one round.
func (t *MemoryTool) unknown(name string) ToolResult {
	names := make([]string, 0)
	for _, m := range memory.Discover(t.Workspace) {
		names = append(names, m.Name)
	}
	return ToolResult{
		Output: fmt.Sprintf("error: unknown memory %s; available memories: %s", quote(name), strings.Join(names, ", ")),
		Failed: true,
	}
}

func isTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes":
		return true
	}
	return false
}

func quote(s string) string { return "\"" + s + "\"" }
