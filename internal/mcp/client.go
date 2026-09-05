package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
)

// Client wraps one connected MCP server: it owns the transport, performs the
// initialize handshake, and exposes the server's tools/resources/prompts.
type Client struct {
	transport Transport
	name      string

	protocolVersion string
	serverInfo      ServerInfo

	toolsChanged atomic.Bool // set on notifications/tools/list_changed

	callMu sync.Mutex // MCP servers process requests sequentially; keep order stable
}

// InitializeParams / InitializeResult model the handshake payloads.
type InitializeParams struct {
	ProtocolVersion string     `json:"protocolVersion"`
	Capabilities    struct{}   `json:"capabilities"`
	ClientInfo      ServerInfo `json:"clientInfo"`
}

type InitializeResult struct {
	ProtocolVersion string     `json:"protocolVersion"`
	ServerInfo      ServerInfo `json:"serverInfo"`
}

// NewClient connects a transport and runs the initialize handshake with the
// given timeout (<=0 means 15s).
func NewClient(name string, transport Transport, timeoutSeconds int) (*Client, error) {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 15
	}
	c := &Client{name: name, transport: transport}
	if stdio, ok := transport.(*StdioTransport); ok {
		stdio.onNotify = c.handleNotification
	}
	ctx, cancel := context.WithTimeout(context.Background(), seconds(timeoutSeconds))
	defer cancel()
	var result InitializeResult
	if err := c.call(ctx, "initialize", InitializeParams{
		ProtocolVersion: ProtocolVersion,
		ClientInfo:      ServerInfo{Name: "tiny-code", Version: "1.0"},
	}, &result); err != nil {
		_ = transport.Close()
		return nil, fmt.Errorf("mcp server %q: initialize: %w", name, err)
	}
	c.protocolVersion = result.ProtocolVersion
	if c.protocolVersion == "" {
		c.protocolVersion = ProtocolVersion
	}
	c.serverInfo = result.ServerInfo
	if err := transport.Notify("notifications/initialized", nil); err != nil {
		_ = transport.Close()
		return nil, fmt.Errorf("mcp server %q: initialized notification: %w", name, err)
	}
	return c, nil
}

func (c *Client) handleNotification(method string, params json.RawMessage) {
	if method == "notifications/tools/list_changed" {
		c.toolsChanged.Store(true)
	}
}

// ToolsChanged reports whether the server signaled a tools change since the
// last ListTools.
func (c *Client) ToolsChanged() bool { return c.toolsChanged.Load() }

// call performs one JSON-RPC request and decodes the result into out.
func (c *Client) call(ctx context.Context, method string, params interface{}, out interface{}) error {
	c.callMu.Lock()
	defer c.callMu.Unlock()
	result, err := c.transport.Send(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil || len(result) == 0 {
		return nil
	}
	if err := json.Unmarshal(result, out); err != nil {
		return fmt.Errorf("mcp server %q: decode %s result: %w", c.name, method, err)
	}
	return nil
}

// ListTools returns the server's tools, following pagination cursors.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var out []Tool
	cursor := ""
	for {
		params := map[string]string{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var result struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor,omitempty"`
		}
		if err := c.call(ctx, "tools/list", params, &result); err != nil {
			return nil, err
		}
		out = append(out, result.Tools...)
		if result.NextCursor == "" {
			break
		}
		cursor = result.NextCursor
	}
	c.toolsChanged.Store(false)
	return out, nil
}

// CallTool invokes a tool with the raw JSON arguments and returns the result.
func (c *Client) CallTool(ctx context.Context, name string, arguments json.RawMessage) (*CallToolResult, error) {
	params := map[string]json.RawMessage{"name": json.RawMessage(marshalString(name))}
	if len(arguments) > 0 {
		params["arguments"] = arguments
	}
	var result CallToolResult
	if err := c.call(ctx, "tools/call", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ListResources returns the server's resources, following pagination.
func (c *Client) ListResources(ctx context.Context) ([]Resource, error) {
	var out []Resource
	cursor := ""
	for {
		params := map[string]string{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var result struct {
			Resources  []Resource `json:"resources"`
			NextCursor string     `json:"nextCursor,omitempty"`
		}
		if err := c.call(ctx, "resources/list", params, &result); err != nil {
			return nil, err
		}
		out = append(out, result.Resources...)
		if result.NextCursor == "" {
			break
		}
		cursor = result.NextCursor
	}
	return out, nil
}

// ReadResource reads one resource by URI.
func (c *Client) ReadResource(ctx context.Context, uri string) (*ReadResourceResult, error) {
	params := map[string]string{"uri": uri}
	var result ReadResourceResult
	if err := c.call(ctx, "resources/read", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ListPrompts returns the server's prompt templates, following pagination.
func (c *Client) ListPrompts(ctx context.Context) ([]Prompt, error) {
	var out []Prompt
	cursor := ""
	for {
		params := map[string]string{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var result struct {
			Prompts    []Prompt `json:"prompts"`
			NextCursor string   `json:"nextCursor,omitempty"`
		}
		if err := c.call(ctx, "prompts/list", params, &result); err != nil {
			return nil, err
		}
		out = append(out, result.Prompts...)
		if result.NextCursor == "" {
			break
		}
		cursor = result.NextCursor
	}
	return out, nil
}

// GetPrompt renders a prompt template. argumentsJSON is the raw JSON object
// of template arguments (may be empty).
func (c *Client) GetPrompt(ctx context.Context, name string, argumentsJSON json.RawMessage) (*GetPromptResult, error) {
	params := map[string]json.RawMessage{"name": json.RawMessage(marshalString(name))}
	if len(argumentsJSON) > 0 {
		params["arguments"] = argumentsJSON
	}
	var result GetPromptResult
	if err := c.call(ctx, "prompts/get", params, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ServerName returns the server name from configuration.
func (c *Client) ServerName() string { return c.name }

// ServerDescription returns the peer's name/version from the handshake.
func (c *Client) ServerDescription() ServerInfo { return c.serverInfo }

// Close shuts the transport down.
func (c *Client) Close() error { return c.transport.Close() }

func marshalString(s string) json.RawMessage {
	data, _ := json.Marshal(s)
	return data
}
