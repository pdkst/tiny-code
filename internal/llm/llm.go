package llm

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"tiny-code/internal/config"
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Request struct {
	SystemPrompt string
	Messages     []Message
	Model        string
	MaxTokens    int
	Temperature  float64
}

type Event struct {
	Text string
	Done bool
}

type Client interface {
	Stream(context.Context, Request, func(Event) error) error
}

func NewClient(cfg *config.Config) (Client, error) {
	httpClient := &http.Client{Timeout: time.Duration(cfg.Shell.TimeoutSeconds) * time.Second}
	switch cfg.Provider.Type {
	case "anthropic":
		return &AnthropicClient{baseURL: cfg.Provider.BaseURL, apiKey: cfg.Provider.APIKey, httpClient: httpClient}, nil
	case "openai":
		return &OpenAIClient{baseURL: cfg.Provider.BaseURL, apiKey: cfg.Provider.APIKey, httpClient: httpClient}, nil
	default:
		return nil, fmt.Errorf("unsupported provider: %s", cfg.Provider.Type)
	}
}
