// Package acp implements the agent side of the Agent Client Protocol
// (agentclientprotocol.com, protocolVersion 1) — a JSON-RPC 2.0 contract that
// lets editors such as Zed drive tinycode over stdio. The wire framing is
// newline-delimited JSON, mirroring the hand-rolled JSON-RPC client in
// internal/mcp.
package acp

import "encoding/json"

// protocolVersion is the ACP revision this agent speaks.
const protocolVersion = 1

// JSON-RPC error codes used by this server.
const (
	errParse          = -32700
	errInvalidReq     = -32600
	errMethodNotFound = -32601
	errInvalidParams  = -32602
	errInternal       = -32603
)

// --- JSON-RPC envelope ---

// rpcMessage is one line of the ndjson stream. A message is a request when it
// carries both id and method, a response when it carries id and (result|error),
// and a notification when it carries only method.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// --- initialize ---

// Implementation names one protocol endpoint (client or agent).
type Implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

type ClientCapabilities struct {
	FS struct {
		ReadTextFile  bool `json:"readTextFile,omitempty"`
		WriteTextFile bool `json:"writeTextFile,omitempty"`
	} `json:"fs,omitempty"`
	Terminal bool `json:"terminal,omitempty"`
}

type InitializeRequest struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities ClientCapabilities `json:"clientCapabilities"`
	ClientInfo         *Implementation    `json:"clientInfo,omitempty"`
}

type AgentCapabilities struct {
	// LoadSession allows clients to restore persisted conversations via
	// session/load.
	LoadSession bool `json:"loadSession"`
}

type InitializeResponse struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentCapabilities AgentCapabilities `json:"agentCapabilities"`
	AuthMethods       []any             `json:"authMethods"`
	AgentInfo         *Implementation   `json:"agentInfo,omitempty"`
}

// --- session lifecycle ---

type NewSessionRequest struct {
	Cwd        string `json:"cwd"`
	MCPServers []any  `json:"mcpServers,omitempty"`
}

type NewSessionResponse struct {
	SessionID string            `json:"sessionId"`
	Modes     *SessionModeState `json:"modes,omitempty"`
}

type LoadSessionRequest struct {
	SessionID  string `json:"sessionId"`
	Cwd        string `json:"cwd"`
	MCPServers []any  `json:"mcpServers,omitempty"`
}

type LoadSessionResponse struct {
	Modes *SessionModeState `json:"modes,omitempty"`
}

// SessionMode is one selectable permission mode. The ids mirror tinycode's
// safety modes (read/write/plan/bypass) so session/set_mode maps 1:1.
type SessionMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type SessionModeState struct {
	CurrentModeID  string        `json:"currentModeId"`
	AvailableModes []SessionMode `json:"availableModes"`
}

type SetModeRequest struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
}

type CancelRequest struct {
	SessionID string `json:"sessionId"`
}

// --- prompt turn ---

type PromptRequest struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
}

// StopReason values returned from session/prompt.
const (
	StopEndTurn     = "end_turn"
	StopMaxTokens   = "max_tokens"
	StopRefusal     = "refusal"
	StopCancelled   = "cancelled"
	StopMaxTurnReqs = "max_turn_requests"
)

type PromptResponse struct {
	StopReason string `json:"stopReason"`
}

// --- content blocks ---

// ContentBlock is the ACP prompt/update payload. Blocks are a tagged union on
// Type; this struct carries the fields tinycode consumes (text and embedded
// resource text). Image/audio blocks are rejected at the prompt boundary.
type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	URI  string `json:"uri,omitempty"`
	// Resource carries the payload of a "resource" block (embedded file text).
	Resource *EmbeddedResource `json:"resource,omitempty"`
}

type EmbeddedResource struct {
	URI      string `json:"uri"`
	MIMEType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
}

// --- session/update notifications ---

// session/update discriminant values.
const (
	UpdateUserMessageChunk  = "user_message_chunk"
	UpdateAgentMessageChunk = "agent_message_chunk"
	UpdateAgentThoughtChunk = "agent_thought_chunk"
	UpdateToolCall          = "tool_call"
	UpdateToolCallUpdate    = "tool_call_update"
	UpdatePlan              = "plan"
	UpdateCurrentMode       = "current_mode_update"
)

// ToolKind and ToolCallStatus enumerate the ACP tool card fields.
const (
	KindRead    = "read"
	KindEdit    = "edit"
	KindDelete  = "delete"
	KindMove    = "move"
	KindSearch  = "search"
	KindExecute = "execute"
	KindThink   = "think"
	KindFetch   = "fetch"
	KindOther   = "other"

	StatusPending    = "pending"
	StatusInProgress = "in_progress"
	StatusCompleted  = "completed"
	StatusFailed     = "failed"
)

// ToolCallUpdate is sent both as the initial "tool_call" notification and as
// subsequent "tool_call_update" notifications; the discriminant decides.
type ToolCallUpdate struct {
	SessionUpdate string             `json:"sessionUpdate"`
	ToolCallID    string             `json:"toolCallId"`
	Title         string             `json:"title,omitempty"`
	Kind          string             `json:"kind,omitempty"`
	Status        string             `json:"status,omitempty"`
	Content       []ToolCallContent  `json:"content,omitempty"`
	Locations     []ToolCallLocation `json:"locations,omitempty"`
	RawInput      any                `json:"rawInput,omitempty"`
	RawOutput     any                `json:"rawOutput,omitempty"`
}

// ToolCallLocation points at a file the tool touched (display metadata only).
type ToolCallLocation struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

// ToolCallContent attaches output to a tool card: either an embedded content
// block or a file diff (oldText nil = new file).
type ToolCallContent struct {
	Type    string        `json:"type"`
	Content *ContentBlock `json:"content,omitempty"`
	Diff    *ToolCallDiff `json:"diff,omitempty"`
}

type ToolCallDiff struct {
	Path    string  `json:"path"`
	OldText *string `json:"oldText"`
	NewText string  `json:"newText"`
}

// PlanEntry is one task-list item (priority: high|medium|low).
type PlanEntry struct {
	Content  string `json:"content"`
	Priority string `json:"priority"`
	Status   string `json:"status"`
}

type planUpdate struct {
	SessionUpdate string      `json:"sessionUpdate"`
	Entries       []PlanEntry `json:"entries"`
}

type currentModeUpdate struct {
	SessionUpdate string `json:"sessionUpdate"`
	CurrentModeID string `json:"currentModeId"`
}

// --- permissions ---

// PermissionOptionKind values for request_permission options.
const (
	PermAllowOnce    = "allow_once"
	PermAllowAlways  = "allow_always"
	PermRejectOnce   = "reject_once"
	PermRejectAlways = "reject_always"
)

type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type RequestPermissionRequest struct {
	SessionID string             `json:"sessionId"`
	ToolCall  ToolCallUpdate     `json:"toolCall"`
	Options   []PermissionOption `json:"options"`
}

type PermissionOutcome struct {
	Outcome  string `json:"outcome"` // "selected" | "cancelled"
	OptionID string `json:"optionId,omitempty"`
}

// --- helpers ---

// sessionUpdateParams wraps an update payload into session/update params.
func sessionUpdateParams(sessionID string, update any) map[string]any {
	return map[string]any{"sessionId": sessionID, "update": update}
}
