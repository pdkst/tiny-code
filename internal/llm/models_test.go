package llm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tinycode/internal/config"
)

func TestAnthropicListModelsPagination(t *testing.T) {
	var gotKey, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if q := r.URL.Query().Get("limit"); q != "100" {
			t.Errorf("expected limit=100, got %q", q)
		}
		gotKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		w.Header().Set("content-type", "application/json")
		switch r.URL.Query().Get("after_id") {
		case "":
			fmt.Fprintf(w, `{"data":[{"id":"claude-a","display_name":"Model A"},{"id":"claude-b","display_name":"Model B"}],"has_more":true,"last_id":"claude-b"}`)
		case "claude-b":
			fmt.Fprintf(w, `{"data":[{"id":"claude-c","display_name":"Model C"}],"has_more":false}`)
		default:
			t.Errorf("unexpected after_id cursor")
		}
	}))
	defer srv.Close()

	client := &AnthropicClient{baseURL: srv.URL, apiKey: "test-key", httpClient: srv.Client()}
	models, err := client.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if gotKey != "test-key" || gotVersion != "2023-06-01" {
		t.Errorf("headers not sent: x-api-key=%q anthropic-version=%q", gotKey, gotVersion)
	}
	if len(models) != 3 {
		t.Fatalf("expected 3 models across pages, got %d: %+v", len(models), models)
	}
	if models[0].ID != "claude-a" || models[0].DisplayName != "Model A" || models[2].ID != "claude-c" {
		t.Errorf("unexpected models: %+v", models)
	}
}

func TestOpenAIListModels(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// baseURL already carries the version prefix (/v1), same convention
		// as /chat/completions — the final request path is /v1/models.
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		gotAuth = r.Header.Get("authorization")
		w.Header().Set("content-type", "application/json")
		fmt.Fprintf(w, `{"object":"list","data":[{"id":"glm-5.3"},{"id":""},{"id":"glm-4-lite"}]}`)
	}))
	defer srv.Close()

	client := &OpenAIClient{baseURL: srv.URL + "/v1", apiKey: "test-key", httpClient: srv.Client()}
	models, err := client.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if gotAuth != "Bearer test-key" {
		t.Errorf("expected bearer auth, got %q", gotAuth)
	}
	// Empty IDs are skipped.
	if len(models) != 2 || models[0].ID != "glm-5.3" || models[1].ID != "glm-4-lite" {
		t.Errorf("unexpected models: %+v", models)
	}
}

func TestListModelsDispatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		fmt.Fprintf(w, `{"data":[{"id":"m1"}]}`)
	}))
	defer srv.Close()

	cfg := &config.Config{
		Provider: config.ProviderConfig{Type: "openai"},
		ProviderKeys: map[string]config.ProviderCredentials{
			"openai": {Type: "openai", APIKey: "k", BaseURL: srv.URL + "/v1"},
		},
	}
	models, err := ListModels(context.Background(), cfg)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "m1" {
		t.Errorf("unexpected models: %+v", models)
	}

	cfg.Provider.Type = "unknown"
	if _, err := ListModels(context.Background(), cfg); err == nil {
		t.Error("expected error for unsupported provider")
	}
}

func TestListModelsErrorSurfaced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintf(w, `{"error":{"message":"invalid api key"}}`)
	}))
	defer srv.Close()

	client := &OpenAIClient{baseURL: srv.URL, apiKey: "bad", httpClient: srv.Client()}
	_, err := client.ListModels(context.Background())
	if err == nil {
		t.Fatal("expected error for 401 response")
	}
	if want := "invalid api key"; !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "401") {
		t.Errorf("error %q should contain %q and status", err.Error(), want)
	}
}
