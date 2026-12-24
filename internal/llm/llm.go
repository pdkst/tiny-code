package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"tinycode/internal/config"
)

// ToolDef is the provider-agnostic tool definition for LLM API requests.
type ToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ContentBlock represents a rich content block in a message.
type ContentBlock struct {
	Type    string `json:"type"`               // "text", "tool_use", "tool_result"
	Text    string `json:"text,omitempty"`     // for type="text"
	ID      string `json:"id,omitempty"`       // for type="tool_use" and "tool_result" (tool_use_id)
	Name    string `json:"name,omitempty"`     // for type="tool_use"
	Input   string `json:"input,omitempty"`    // for type="tool_use" — JSON string
	Content string `json:"content,omitempty"`  // for type="tool_result"
	IsError bool   `json:"is_error,omitempty"` // for type="tool_result"
	// for type="image": base64 image payload and its MIME type.
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
}

// Message represents a conversation message with optional rich content blocks.
type Message struct {
	Role    string         `json:"role"`
	Content []ContentBlock `json:"content"`
}

// TextMessage creates a simple text-only message.
func TextMessage(role, text string) Message {
	return Message{
		Role:    role,
		Content: []ContentBlock{{Type: "text", Text: text}},
	}
}

// ToolResultMessage creates a tool result message for sending back to the model.
func ToolResultMessage(toolUseID, content string, isError bool) Message {
	return Message{
		Role: "user",
		Content: []ContentBlock{
			{Type: "tool_result", ID: toolUseID, Content: content, IsError: isError},
		},
	}
}

// MessageText extracts plain text from a message's content blocks.
func MessageText(msg Message) string {
	var b strings.Builder
	for _, block := range msg.Content {
		if block.Type == "text" && block.Text != "" {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}

// Request is the LLM API request.
type Request struct {
	SystemPrompt string
	Messages     []Message
	Model        string
	MaxTokens    int
	Temperature  float64
	Tools        []ToolDef
}

// Usage reports token consumption of one LLM request as parsed from the
// provider's streaming response; zero fields mean the provider didn't report
// usage for this request.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// StreamResponse captures the full response after streaming completes.
type StreamResponse struct {
	TextContent     string
	ThinkingContent string
	ToolCalls       []ToolCallEvent
	StopReason      string // "end_turn", "tool_use", "stop", "tool_calls"
	Usage           Usage
}

// ToolCallEvent represents a completed tool call from the model.
type ToolCallEvent struct {
	ID    string
	Name  string
	Input string // complete JSON input string
}

// Event is a streaming event.
type Event struct {
	Text     string
	Thinking string
	Done     bool
}

// Client interface for LLM providers.
type Client interface {
	Stream(ctx context.Context, req Request, handler func(Event) error) (*StreamResponse, error)
}

// DynamicClient delegates to the appropriate provider client based on current Config state.
type DynamicClient struct {
	cfg        *config.Config
	httpClient *http.Client
	client     Client
	lastType   string
	lastKey    string
	lastURL    string
}

func (d *DynamicClient) Stream(ctx context.Context, req Request, handler func(Event) error) (*StreamResponse, error) {
	currentType := d.cfg.ProviderType()
	currentKey := d.cfg.APIKey()
	currentURL := d.cfg.BaseURL()
	if d.client == nil || d.lastType != currentType || d.lastKey != currentKey || d.lastURL != currentURL {
		d.lastType = currentType
		d.lastKey = currentKey
		d.lastURL = currentURL
		switch currentType {
		case "anthropic":
			d.client = &AnthropicClient{baseURL: currentURL, apiKey: currentKey, httpClient: d.httpClient}
		case "openai":
			d.client = &OpenAIClient{baseURL: currentURL, apiKey: currentKey, httpClient: d.httpClient}
		default:
			return nil, fmt.Errorf("unsupported provider: %s", d.cfg.Provider.Type)
		}
	}
	return d.client.Stream(ctx, req, handler)
}

func NewClient(cfg *config.Config) (Client, error) {
	timeout := cfg.API.TimeoutSeconds
	if timeout <= 0 {
		timeout = 300
	}
	httpClient := &http.Client{Timeout: time.Duration(timeout) * time.Second}
	return &DynamicClient{cfg: cfg, httpClient: httpClient}, nil
}

type apiError struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
	Message string `json:"message"`
}

func extractErrorMessage(body []byte) string {
	var errResp apiError
	if err := json.Unmarshal(body, &errResp); err == nil {
		if errResp.Error.Message != "" {
			return errResp.Error.Message
		}
		if errResp.Message != "" {
			return errResp.Message
		}
	}
	raw := strings.TrimSpace(string(body))
	if len(raw) > 200 {
		return raw[:200] + "..."
	}
	return raw
}
