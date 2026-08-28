package llm

import (
	"encoding/json"
	"strings"
)

// --- Anthropic wire format types ---

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicContentBlock struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	Thinking  string `json:"thinking,omitempty"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Input     string `json:"input,omitempty"`

	// tool_result fields
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
}

type anthropicMessage struct {
	Role    string                `json:"role"`
	Content []anthropicContentBlock `json:"content"`
}

// --- OpenAI wire format types ---

type openAITool struct {
	Type     string      `json:"type"`
	Function openAIFunc  `json:"function"`
}

type openAIFunc struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type openAIToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    string           `json:"content,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

// --- Translation functions ---

func toAnthropicTools(defs []ToolDef) []anthropicTool {
	result := make([]anthropicTool, 0, len(defs))
	for _, def := range defs {
		result = append(result, anthropicTool{
			Name:        def.Name,
			Description: def.Description,
			InputSchema: def.Parameters,
		})
	}
	return result
}

func toOpenAITools(defs []ToolDef) []openAITool {
	result := make([]openAITool, 0, len(defs))
	for _, def := range defs {
		result = append(result, openAITool{
			Type:     "function",
			Function: openAIFunc{Name: def.Name, Description: def.Description, Parameters: def.Parameters},
		})
	}
	return result
}

func toAnthropicMessages(msgs []Message) []anthropicMessage {
	result := make([]anthropicMessage, 0, len(msgs))
	for _, msg := range msgs {
		wire := anthropicMessage{Role: msg.Role, Content: make([]anthropicContentBlock, 0, len(msg.Content))}
		for _, block := range msg.Content {
			switch block.Type {
			case "text":
				wire.Content = append(wire.Content, anthropicContentBlock{Type: "text", Text: block.Text})
			case "tool_use":
				wire.Content = append(wire.Content, anthropicContentBlock{Type: "tool_use", ID: block.ID, Name: block.Name, Input: block.Input})
			case "tool_result":
				wire.Content = append(wire.Content, anthropicContentBlock{
					Type:      "tool_result",
					ToolUseID: block.ID,
					Content:   block.Content,
					IsError:   block.IsError,
				})
			}
		}
		result = append(result, wire)
	}
	return result
}

func toOpenAIMessages(msgs []Message) []openAIMessage {
	result := make([]openAIMessage, 0, len(msgs))
	for _, msg := range msgs {
		// Check if message contains tool_use blocks → assistant message with tool_calls
		hasToolUse := false
		for _, block := range msg.Content {
			if block.Type == "tool_use" {
				hasToolUse = true
				break
			}
		}

		if hasToolUse {
			wire := openAIMessage{Role: msg.Role, ToolCalls: make([]openAIToolCall, 0)}
			textParts := make([]string, 0)
			for _, block := range msg.Content {
				switch block.Type {
				case "text":
					if block.Text != "" {
						textParts = append(textParts, block.Text)
					}
				case "tool_use":
					wire.ToolCalls = append(wire.ToolCalls, openAIToolCall{
						ID:   block.ID,
						Type: "function",
						Function: struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						}{Name: block.Name, Arguments: block.Input},
					})
				}
			}
			if len(textParts) > 0 {
				wire.Content = strings.Join(textParts, "")
			}
			result = append(result, wire)
			continue
		}

		// Check if message contains tool_result blocks → role="tool" messages (one per result)
		hasToolResult := false
		for _, block := range msg.Content {
			if block.Type == "tool_result" {
				hasToolResult = true
				break
			}
		}

		if hasToolResult {
			for _, block := range msg.Content {
				if block.Type == "tool_result" {
					result = append(result, openAIMessage{
						Role:       "tool",
						Content:    block.Content,
						ToolCallID: block.ID,
					})
				}
				// Text blocks in a tool_result message are ignored by OpenAI
			}
			continue
		}

		// Plain text message
		wire := openAIMessage{Role: msg.Role}
		textParts := make([]string, 0)
		for _, block := range msg.Content {
			if block.Type == "text" && block.Text != "" {
				textParts = append(textParts, block.Text)
			}
		}
		wire.Content = strings.Join(textParts, "")
		result = append(result, wire)
	}
	return result
}