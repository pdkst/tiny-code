package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type AnthropicClient struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

type anthropicRequest struct {
	Model       string             `json:"model"`
	MaxTokens   int                `json:"max_tokens"`
	Temperature float64            `json:"temperature"`
	System      string             `json:"system,omitempty"`
	Stream      bool               `json:"stream"`
	Messages    []anthropicMessage `json:"messages"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
}

type anthropicContentBlockDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text,omitempty"`
	PartialJSON string `json:"partial_json,omitempty"`
}

type anthropicEvent struct {
	Type         string                      `json:"type"`
	Index        int                         `json:"index,omitempty"`
	ContentBlock *anthropicContentBlock      `json:"content_block,omitempty"`
	Delta        *anthropicContentBlockDelta `json:"delta,omitempty"`
	Message      *struct {
		StopReason string `json:"stop_reason"`
		// message_start carries the request's input token count.
		Usage *struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage,omitempty"`
	} `json:"message,omitempty"`
	// message_delta carries the final output token count at the top level.
	Usage *struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage,omitempty"`
}

func (c *AnthropicClient) Stream(ctx context.Context, req Request, handler func(Event) error) (*StreamResponse, error) {
	payload := anthropicRequest{
		Model:       req.Model,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		System:      req.SystemPrompt,
		Stream:      true,
		Messages:    toAnthropicMessages(req.Messages),
		Tools:       toAnthropicTools(req.Tools),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal anthropic request: %w", err)
	}
	endpoint := strings.TrimRight(c.baseURL, "/") + "/v1/messages"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create anthropic request: %w", err)
	}
	httpReq.Header.Set("content-type", "application/json")
	httpReq.Header.Set("x-api-key", c.apiKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	httpReq.Header.Set("accept", "text/event-stream")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("anthropic request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(resp.Body)
		msg := extractErrorMessage(data)
		return nil, fmt.Errorf("anthropic error (%d): %s", resp.StatusCode, msg)
	}

	// Stateful accumulation for tool_use blocks
	toolUseAccum := map[int]*ToolCallEvent{} // index → accumulated call
	var textContent strings.Builder
	var thinkingContent strings.Builder
	var stopReason string
	var usage Usage

	parseErr := parseSSE(resp.Body, func(data string) error {
		var event anthropicEvent
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return nil
		}
		switch event.Type {
		case "content_block_start":
			if event.ContentBlock != nil && event.ContentBlock.Type == "tool_use" {
				toolUseAccum[event.Index] = &ToolCallEvent{
					ID:   event.ContentBlock.ID,
					Name: event.ContentBlock.Name,
				}
			}
			if event.ContentBlock != nil && event.ContentBlock.Type == "thinking" {
				// Thinking block started
			}
		case "content_block_delta":
			if event.Delta != nil {
				if event.Delta.Type == "text_delta" && event.Delta.Text != "" {
					textContent.WriteString(event.Delta.Text)
					if err := handler(Event{Text: event.Delta.Text}); err != nil {
						return err
					}
				}
				if event.Delta.Type == "thinking_delta" && event.Delta.Text != "" {
					thinkingContent.WriteString(event.Delta.Text)
					if err := handler(Event{Thinking: event.Delta.Text}); err != nil {
						return err
					}
				}
				if event.Delta.Type == "input_json_delta" && event.Delta.PartialJSON != "" {
					acc, ok := toolUseAccum[event.Index]
					if ok {
						acc.Input += event.Delta.PartialJSON
					}
				}
			}
		case "message_start":
			if event.Message != nil {
				if event.Message.StopReason != "" {
					stopReason = event.Message.StopReason
				}
				if event.Message.Usage != nil {
					usage.InputTokens = event.Message.Usage.InputTokens
				}
			}
		case "message_delta":
			// Anthropic may send stop_reason in message_delta as well
			// Parse delta for stop_reason
			if event.Usage != nil && event.Usage.OutputTokens > 0 {
				usage.OutputTokens = event.Usage.OutputTokens
			}
			var deltaEvent struct {
				Delta struct {
					StopReason string `json:"stop_reason"`
				} `json:"delta"`
			}
			if err := json.Unmarshal([]byte(data), &deltaEvent); err == nil && deltaEvent.Delta.StopReason != "" {
				stopReason = deltaEvent.Delta.StopReason
			}
		case "message_stop":
			// Nothing extra to do
		}
		return nil
	})
	if parseErr != nil {
		return nil, parseErr
	}

	sr := &StreamResponse{
		TextContent:     textContent.String(),
		ThinkingContent: thinkingContent.String(),
		StopReason:      stopReason,
		Usage:           usage,
	}
	for i := 0; i < len(toolUseAccum); i++ {
		if tc, ok := toolUseAccum[i]; ok {
			sr.ToolCalls = append(sr.ToolCalls, *tc)
		}
	}

	if err := handler(Event{Done: true}); err != nil {
		return nil, err
	}
	return sr, nil
}

func parseSSE(reader io.Reader, handle func(data string) error) error {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if err := handle(data); err != nil {
			return err
		}
	}
	return scanner.Err()
}
