// Package mcp implements a minimal Model Context Protocol client.
//
// It speaks JSON-RPC 2.0 over the two transports that matter locally:
// stdio (spawned server process, newline-delimited JSON) and streamable HTTP
// (POST to a single endpoint, JSON or SSE responses). After the initialize
// handshake it discovers tools, resources and prompts and can invoke them.
package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
)

// joinLines joins non-empty parts with newlines.
func joinLines(parts []string) string {
	return strings.Join(parts, "\n")
}

// ProtocolVersion is the MCP spec version this client speaks. The server may
// negotiate a different version in the initialize response; the client uses
// whatever the server returns.
const ProtocolVersion = "2025-06-18"

// --- JSON-RPC 2.0 wire types ---

type rpcRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int64       `json:"id"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type rpcNotification struct {
	JSONRPC string      `json:"jsonrpc"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	msg := "json-rpc error"
	if e != nil {
		msg = fmt.Sprintf("json-rpc error %d: %s", e.Code, e.Message)
		if len(e.Data) > 0 {
			msg += " (" + string(e.Data) + ")"
		}
	}
	return msg
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// --- MCP result types ---

// Tool describes a tool exposed by an MCP server.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// Resource describes a readable resource exposed by an MCP server.
type Resource struct {
	URI         string `json:"uri"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// Prompt describes a prompt template exposed by an MCP server.
type Prompt struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Arguments   json.RawMessage `json:"arguments,omitempty"`
}

// ServerInfo identifies the peer from the initialize handshake.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// ContentBlock is one entry of a tool/resource result's content array. Only
// text content is extracted for the model; other block types are noted.
type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// CallToolResult is the result of tools/call.
type CallToolResult struct {
	Content    []ContentBlock  `json:"content,omitempty"`
	IsError    bool            `json:"isError,omitempty"`
	Structured json.RawMessage `json:"structuredContent,omitempty"`
}

// Text flattens the content blocks into the plain text the model sees.
func (r *CallToolResult) Text() string {
	var parts []string
	for _, block := range r.Content {
		switch block.Type {
		case "text":
			if block.Text != "" {
				parts = append(parts, block.Text)
			}
		default:
			parts = append(parts, "["+block.Type+" content]")
		}
	}
	if len(parts) == 0 && len(r.Structured) > 0 {
		parts = append(parts, string(r.Structured))
	}
	return joinLines(parts)
}

// ReadResourceResult is the result of resources/read.
type ReadResourceResult struct {
	Contents []ResourceContents `json:"contents,omitempty"`
}

// ResourceContents is one resource payload; text or blob (base64).
type ResourceContents struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

// Text flattens resource contents for the model.
func (r *ReadResourceResult) Text() string {
	parts := make([]string, 0, len(r.Contents))
	for _, c := range r.Contents {
		if c.Text != "" {
			parts = append(parts, c.Text)
			continue
		}
		if c.Blob != "" {
			parts = append(parts, fmt.Sprintf("[binary resource %s (%s), %d base64 bytes]", c.URI, c.MimeType, len(c.Blob)))
		}
	}
	return joinLines(parts)
}

// GetPromptResult is the result of prompts/get.
type GetPromptResult struct {
	Description string       `json:"description,omitempty"`
	Messages    []PromptData `json:"messages,omitempty"`
}

// PromptData is one message of a prompt template result.
type PromptData struct {
	Role    string       `json:"role,omitempty"`
	Content ContentBlock `json:"content"`
}

// Text flattens prompt messages into a transcript the model can follow.
func (r *GetPromptResult) Text() string {
	parts := make([]string, 0, len(r.Messages))
	for _, m := range r.Messages {
		role := m.Role
		if role == "" {
			role = "user"
		}
		text := m.Content.Text
		if m.Content.Type != "text" && m.Content.Type != "" {
			text = "[" + m.Content.Type + " content]"
		}
		parts = append(parts, role+": "+text)
	}
	return joinLines(parts)
}
