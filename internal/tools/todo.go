package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

// TodoItem is one entry of the session task list.
type TodoItem struct {
	Content string `json:"content"`
	Status  string `json:"status"` // pending | in_progress | completed
}

// TodoStore is the shared session task list the TodoWrite tool mutates. It is
// owned by the runtime and survives across tool calls.
type TodoStore struct {
	mu    sync.Mutex
	items []TodoItem
}

// Items returns a copy of the current list.
func (s *TodoStore) Items() []TodoItem {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]TodoItem(nil), s.items...)
}

// Replace swaps the whole list, mirroring the tool input semantics.
func (s *TodoStore) Replace(items []TodoItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = items
}

// todoWriteSchema is the fixed JSON Schema: the todos parameter is an array
// of objects, which the map[string]string input shape cannot express, so the
// tool consumes raw input.
const todoWriteSchema = `{
  "type": "object",
  "properties": {
    "todos": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "content": {"type": "string", "description": "Short task description"},
          "status": {"type": "string", "enum": ["pending", "in_progress", "completed"]}
        },
        "required": ["content", "status"]
      }
    }
  },
  "required": ["todos"]
}`

// --- todo_write tool ---
type TodoWriteTool struct {
	store *TodoStore
}

func (t *TodoWriteTool) Name() string { return "todo_write" }
func (t *TodoWriteTool) Description() string {
	return "Update the session task list. Send the FULL list every call (it replaces the previous one). Use it to track multi-step work: mark items in_progress while working on them and completed when done."
}
func (t *TodoWriteTool) Parameters() ToolParams {
	return ToolParams{Schema: json.RawMessage(todoWriteSchema)}
}
func (t *TodoWriteTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	return ToolResult{Output: "todo_write requires raw JSON input", Failed: true}, nil
}
func (t *TodoWriteTool) ExecuteRaw(ctx context.Context, rawInput string) (ToolResult, error) {
	var payload struct {
		Todos []TodoItem `json:"todos"`
	}
	if err := json.Unmarshal([]byte(rawInput), &payload); err != nil {
		return ToolResult{Output: "invalid input: " + err.Error(), Failed: true}, nil
	}
	for _, it := range payload.Todos {
		switch it.Status {
		case "pending", "in_progress", "completed":
		default:
			return ToolResult{Output: fmt.Sprintf("invalid status %q (want pending|in_progress|completed)", it.Status), Failed: true}, nil
		}
		if it.Content == "" {
			return ToolResult{Output: "todo item content must not be empty", Failed: true}, nil
		}
	}
	t.store.Replace(payload.Todos)
	return ToolResult{Output: formatTodos(payload.Todos)}, nil
}

// formatTodos renders the list the way the model (and a status line) reads it.
func formatTodos(items []TodoItem) string {
	if len(items) == 0 {
		return "no todos"
	}
	out := ""
	for _, it := range items {
		mark := "[ ]"
		switch it.Status {
		case "in_progress":
			mark = "[~]"
		case "completed":
			mark = "[x]"
		}
		out += mark + " " + it.Content + "\n"
	}
	return out
}
