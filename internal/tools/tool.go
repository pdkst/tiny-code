package tools

import (
	"context"
	"encoding/json"
)

// Tool is the unified interface for all tools that can be injected into LLM requests.
type Tool interface {
	Name() string
	Description() string
	Parameters() ToolParams
	Execute(ctx context.Context, input map[string]string) (ToolResult, error)
}

// ToolParams describes the JSON Schema parameters for a tool.
type ToolParams struct {
	Type       string                  `json:"type"`
	Properties map[string]ToolProperty `json:"properties"`
	Required   []string                `json:"required"`
}

// ToolProperty describes a single parameter property.
type ToolProperty struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum,omitempty"`
}

// ToolResult holds the output of a tool execution.
type ToolResult struct {
	Output  string
	Pending *PendingWrite // non-nil when user confirmation is needed (write/edit)
	Failed  bool
}

// ToolDefJSON returns the parameters as a raw JSON message for LLM API inclusion.
func (p ToolParams) ToolDefJSON() json.RawMessage {
	data, err := json.Marshal(p)
	if err != nil {
		return json.RawMessage(`{"type":"object"}`)
	}
	return data
}