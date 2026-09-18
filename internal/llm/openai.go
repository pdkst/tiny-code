package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type OpenAIClient struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

type openAIRequest struct {
	Model       string          `json:"model"`
	Messages    []openAIMessage `json:"messages"`
	Temperature float64         `json:"temperature"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
	Stream      bool            `json:"stream"`
	Tools       []openAITool    `json:"tools,omitempty"`
}

type openAIChunk struct {
	Choices []struct {
		Delta struct {
			Content          string                `json:"content"`
			ReasoningContent string                `json:"reasoning_content"`
			ToolCalls        []openAIToolCallDelta `json:"tool_calls,omitempty"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	// Usage appears on the final chunk for providers that report it
	// (OpenAI with stream_options.include_usage, plus most compatible
	// gateways); absent fields leave the zero value.
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage,omitempty"`
}

type openAIToolCallDelta struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function,omitempty"`
	Index int `json:"index"`
}

func (c *OpenAIClient) Stream(ctx context.Context, req Request, handler func(Event) error) (*StreamResponse, error) {
	payload := openAIRequest{
		Model:       req.Model,
		Temperature: req.Temperature,
		MaxTokens:   req.MaxTokens,
		Stream:      true,
		Tools:       toOpenAITools(req.Tools),
	}
	payload.Messages = toOpenAIMessages(req.Messages)
	if req.SystemPrompt != "" {
		payload.Messages = append([]openAIMessage{{Role: "system", Content: req.SystemPrompt}}, payload.Messages...)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal openai request: %w", err)
	}
	endpoint := strings.TrimRight(c.baseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create openai request: %w", err)
	}
	httpReq.Header.Set("content-type", "application/json")
	httpReq.Header.Set("authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("accept", "text/event-stream")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openai request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(resp.Body)
		msg := extractErrorMessage(data)
		return nil, fmt.Errorf("openai error (%d): %s", resp.StatusCode, msg)
	}

	// Stateful accumulation for tool_calls
	toolCallAccum := map[int]*ToolCallEvent{} // index → accumulated call
	var textContent strings.Builder
	var thinkingContent strings.Builder
	var stopReason string
	var usage Usage

	parseErr := parseSSE(resp.Body, func(data string) error {
		if strings.TrimSpace(data) == "[DONE]" {
			return nil
		}
		var chunk openAIChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return nil
		}
		if chunk.Usage != nil {
			usage = Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens}
		}
		for _, choice := range chunk.Choices {
			// Reasoning content delta (thinking)
			if choice.Delta.ReasoningContent != "" {
				thinkingContent.WriteString(choice.Delta.ReasoningContent)
				if err := handler(Event{Thinking: choice.Delta.ReasoningContent}); err != nil {
					return err
				}
			}
			// Text delta
			if choice.Delta.Content != "" {
				textContent.WriteString(choice.Delta.Content)
				if err := handler(Event{Text: choice.Delta.Content}); err != nil {
					return err
				}
			}
			// Tool call deltas — accumulate by index
			for _, tc := range choice.Delta.ToolCalls {
				acc, ok := toolCallAccum[tc.Index]
				if !ok {
					acc = &ToolCallEvent{}
					toolCallAccum[tc.Index] = acc
				}
				if tc.ID != "" {
					acc.ID = tc.ID
				}
				if tc.Function.Name != "" {
					acc.Name = tc.Function.Name
				}
				acc.Input += tc.Function.Arguments
			}
			// Finish reason
			if choice.FinishReason != "" {
				stopReason = choice.FinishReason
			}
		}
		return nil
	})
	if parseErr != nil {
		return nil, parseErr
	}

	// Build final response
	sr := &StreamResponse{
		TextContent:     textContent.String(),
		ThinkingContent: thinkingContent.String(),
		StopReason:      stopReason,
		Usage:           usage,
	}
	// Convert accumulated tool calls
	for i := 0; i < len(toolCallAccum); i++ {
		if tc, ok := toolCallAccum[i]; ok {
			sr.ToolCalls = append(sr.ToolCalls, *tc)
		}
	}
	// Normalize stop reason
	if stopReason == "tool_calls" {
		sr.StopReason = "tool_calls"
	}

	if err := handler(Event{Done: true}); err != nil {
		return nil, err
	}
	return sr, nil
}
