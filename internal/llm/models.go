package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"tinycode/internal/config"
)

// listModelsHTTPTimeout bounds each /models request: listing is a one-shot UI
// action, so it must not hang for the full API timeout.
const listModelsHTTPTimeout = 10 * time.Second

// maxModelPages caps Anthropic pagination so a misbehaving endpoint can't
// loop forever (20 pages × 100 per page is far beyond any real catalog).
const maxModelPages = 20

// ListModels fetches the live model list from the current provider's /models
// endpoint. Unlike Client (streaming chat), this is a one-shot request that
// reads the current provider config directly, so it needs no DynamicClient
// hot-swap bookkeeping and uses its own short-timeout http.Client.
func ListModels(ctx context.Context, cfg *config.Config) ([]config.ModelInfo, error) {
	httpClient := &http.Client{Timeout: listModelsHTTPTimeout}
	switch cfg.ProviderType() {
	case "anthropic":
		client := &AnthropicClient{baseURL: cfg.BaseURL(), apiKey: cfg.APIKey(), httpClient: httpClient}
		return client.ListModels(ctx)
	case "openai":
		client := &OpenAIClient{baseURL: cfg.BaseURL(), apiKey: cfg.APIKey(), httpClient: httpClient}
		return client.ListModels(ctx)
	default:
		return nil, fmt.Errorf("unsupported provider: %s", cfg.Provider.Type)
	}
}

type anthropicModelsPage struct {
	Data []struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"data"`
	HasMore bool   `json:"has_more"`
	LastID  string `json:"last_id"`
}

// ListModels fetches GET /v1/models with pagination (limit=100 per page,
// after_id cursor). Only ID/DisplayName are filled: capability flags are
// catalog knowledge the endpoint does not expose.
func (c *AnthropicClient) ListModels(ctx context.Context) ([]config.ModelInfo, error) {
	base := strings.TrimRight(c.baseURL, "/")
	var models []config.ModelInfo
	after := ""
	for page := 0; page < maxModelPages; page++ {
		endpoint := base + "/v1/models?limit=100"
		if after != "" {
			endpoint += "&after_id=" + url.QueryEscape(after)
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("create anthropic models request: %w", err)
		}
		httpReq.Header.Set("x-api-key", c.apiKey)
		httpReq.Header.Set("anthropic-version", "2023-06-01")
		var out anthropicModelsPage
		if err := doModelsJSON(c.httpClient, httpReq, &out); err != nil {
			return nil, err
		}
		for _, m := range out.Data {
			models = append(models, config.ModelInfo{ID: m.ID, DisplayName: m.DisplayName})
		}
		if !out.HasMore || out.LastID == "" || len(out.Data) == 0 {
			return models, nil
		}
		after = out.LastID
	}
	return models, nil
}

type openAIModelsResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

// ListModels fetches GET /models (OpenAI-compatible; baseURL already includes
// the version prefix, same convention as /chat/completions).
func (c *OpenAIClient) ListModels(ctx context.Context) ([]config.ModelInfo, error) {
	endpoint := strings.TrimRight(c.baseURL, "/") + "/models"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create openai models request: %w", err)
	}
	httpReq.Header.Set("authorization", "Bearer "+c.apiKey)
	var out openAIModelsResponse
	if err := doModelsJSON(c.httpClient, httpReq, &out); err != nil {
		return nil, err
	}
	models := make([]config.ModelInfo, 0, len(out.Data))
	for _, m := range out.Data {
		if m.ID == "" {
			continue
		}
		models = append(models, config.ModelInfo{ID: m.ID})
	}
	return models, nil
}

// doModelsJSON performs a GET and decodes the JSON body, surfacing provider
// error bodies via the same extractor the streaming clients use.
func doModelsJSON(httpClient *http.Client, httpReq *http.Request, out any) error {
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("models request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("models error (%d): %s", resp.StatusCode, extractErrorMessage(data))
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode models response: %w", err)
	}
	return nil
}
