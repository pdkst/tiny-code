package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"tiny-code/internal/mcp"
)

// mcpToolName renders the registry name for one MCP tool: mcp__server__tool.
func mcpToolName(server, tool string) string {
	return "mcp__" + sanitizeMCPName(server) + "__" + sanitizeMCPName(tool)
}

func sanitizeMCPName(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			return r
		default:
			return '_'
		}
	}, s)
}

// MCPTool adapts one tool discovered from an MCP server to the local Tool
// interface. Calls resolve through the Manager so reconnects and catalog
// refreshes stay effective without re-registering the adapter.
type MCPTool struct {
	Manager *mcp.Manager
	Server  string
	Tool    mcp.Tool
	// TimeoutSeconds bounds one tools/call; <=0 falls back to the server config.
	TimeoutSeconds int
}

func (t *MCPTool) Name() string { return mcpToolName(t.Server, t.Tool.Name) }

func (t *MCPTool) Description() string {
	desc := strings.TrimSpace(t.Tool.Description)
	if desc == "" {
		desc = "MCP tool from server " + t.Server
	}
	return fmt.Sprintf("[mcp:%s] %s", t.Server, desc)
}

// Parameters passes the server's JSON Schema through untouched; MCP schemas
// routinely use nested structures the local ToolProperty cannot express.
func (t *MCPTool) Parameters() ToolParams {
	schema := t.Tool.InputSchema
	if len(schema) == 0 {
		schema = json.RawMessage(`{"type":"object"}`)
	}
	return ToolParams{Schema: schema}
}

func (t *MCPTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	// Fallback path for callers that only have the flat map: re-marshal it.
	data, err := json.Marshal(input)
	if err != nil {
		return ToolResult{Output: fmt.Sprintf("error: encode arguments: %v", err), Failed: true}, nil
	}
	return t.ExecuteRaw(ctx, string(data))
}

// ExecuteRaw forwards the model's raw JSON arguments verbatim, preserving
// nested structures.
func (t *MCPTool) ExecuteRaw(ctx context.Context, rawInput string) (ToolResult, error) {
	args := json.RawMessage(rawInput)
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	result, err := t.Manager.CallTool(ctx, t.Server, t.Tool.Name, args, t.TimeoutSeconds)
	if err != nil {
		return ToolResult{Output: fmt.Sprintf("mcp error: %v", err), Failed: true}, nil
	}
	output := result.Text()
	if result.IsError {
		if output == "" {
			output = "mcp tool reported an error without details"
		}
		return ToolResult{Output: output, Failed: true}, nil
	}
	return ToolResult{Output: output}, nil
}

// MCPResourceTool reads one resource from an MCP server. Registered once when
// any connected server exposes resources.
type MCPResourceTool struct {
	Manager *mcp.Manager
}

func (t *MCPResourceTool) Name() string { return "mcp_read_resource" }

func (t *MCPResourceTool) Description() string {
	return "Read a resource exposed by an MCP server. Use /mcp to see available servers and resources."
}

func (t *MCPResourceTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"server": {Type: "string", Description: "MCP server name"},
			"uri":    {Type: "string", Description: "Resource URI to read"},
		},
		Required: []string{"server", "uri"},
	}
}

func (t *MCPResourceTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	server, uri := strings.TrimSpace(input["server"]), strings.TrimSpace(input["uri"])
	if server == "" || uri == "" {
		return ToolResult{Output: "error: server and uri are required", Failed: true}, nil
	}
	result, err := t.Manager.ReadResource(ctx, server, uri)
	if err != nil {
		return ToolResult{Output: fmt.Sprintf("mcp error: %v", err), Failed: true}, nil
	}
	return ToolResult{Output: result.Text()}, nil
}

// MCPPromptTool renders a prompt template from an MCP server. Registered once
// when any connected server exposes prompts.
type MCPPromptTool struct {
	Manager *mcp.Manager
}

func (t *MCPPromptTool) Name() string { return "mcp_get_prompt" }

func (t *MCPPromptTool) Description() string {
	return "Render a prompt template exposed by an MCP server and return its messages. Use /mcp to see available prompts."
}

func (t *MCPPromptTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"server":    {Type: "string", Description: "MCP server name"},
			"name":      {Type: "string", Description: "Prompt template name"},
			"arguments": {Type: "string", Description: "Optional JSON object of template arguments, e.g. {\"lang\":\"go\"}"},
		},
		Required: []string{"server", "name"},
	}
}

func (t *MCPPromptTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	server, name := strings.TrimSpace(input["server"]), strings.TrimSpace(input["name"])
	if server == "" || name == "" {
		return ToolResult{Output: "error: server and name are required", Failed: true}, nil
	}
	arguments := strings.TrimSpace(input["arguments"])
	if arguments != "" && !json.Valid([]byte(arguments)) {
		return ToolResult{Output: "error: arguments must be a JSON object", Failed: true}, nil
	}
	result, err := t.Manager.GetPrompt(ctx, server, name, []byte(arguments))
	if err != nil {
		return ToolResult{Output: fmt.Sprintf("mcp error: %v", err), Failed: true}, nil
	}
	return ToolResult{Output: result.Text()}, nil
}
