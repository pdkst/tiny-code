package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"tinycode/internal/agent"
	"tinycode/internal/safety"
	"tinycode/internal/session"
	"tinycode/internal/tools"
	"tinycode/pkg/types"
)

// Runner is the slice of the agent the ACP server drives (same shape as the
// TUI's Runner minus Compact — slash commands do not apply in editors).
type Runner interface {
	Run(ctx context.Context, state *session.State, input string, onTool func(agent.ToolCall), emit func(string) error) error
	Continue(ctx context.Context, state *session.State, onTool func(agent.ToolCall), emit func(string) error) error
}

// SessionManager is the slice of session.Manager the server persists through.
type SessionManager interface {
	NewSession(mode, model, workspace string) (*session.Session, error)
	SwitchSession(id string) (*session.Session, error)
	AppendLine(line session.Line) error
	Current() *session.Session
	CurrentLines() []session.Line
	UpdateMode(mode string) error
	RenameCurrent(name string) error
	PersistCurrent() error
}

// FileApplier applies an approved pending write to disk.
type FileApplier interface {
	ApplyWrite(path string, content string) error
}

// ServerDeps wires the live runtime into the protocol server.
type ServerDeps struct {
	Runner  Runner
	Manager SessionManager
	Applier FileApplier
	Checker *safety.Checker
	State   *session.State
	Todos   *tools.TodoStore
}

// Server serves one ACP connection: it owns the JSON-RPC plumbing and maps
// agent events onto session/update notifications.
type Server struct {
	conn *rpcConn
	deps ServerDeps

	mu        sync.Mutex
	cancelRun context.CancelFunc
	toolSeq   int
}

// NewServer builds a server speaking ndjson over in/out.
func NewServer(in io.Reader, out io.Writer, deps ServerDeps) *Server {
	s := &Server{conn: newRPCConn(in, out), deps: deps}
	// When the client closes its end, cancel the active run so in-flight
	// prompt handlers wrap up (with stopReason cancelled) and the process
	// can exit instead of waiting on the model forever.
	s.conn.onDrain = func() {
		s.mu.Lock()
		cancel := s.cancelRun
		s.cancelRun = nil
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
	return s
}

// Serve blocks until the inbound stream closes.
func (s *Server) Serve() {
	s.conn.serve(s.handle, s.handleNotify)
}

// handleNotify processes client notifications (session/cancel).
func (s *Server) handleNotify(method string, params json.RawMessage) {
	if method != "session/cancel" {
		return
	}
	var req CancelRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return
	}
	s.mu.Lock()
	cancel := s.cancelRun
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// handle dispatches client requests.
func (s *Server) handle(method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		return s.handleInitialize(params)
	case "session/new":
		return s.handleNewSession(params)
	case "session/load":
		return s.handleLoadSession(params)
	case "session/prompt":
		return s.handlePrompt(params)
	case "session/set_mode":
		return s.handleSetMode(params)
	default:
		return nil, &rpcError{Code: errMethodNotFound, Message: "method not found: " + method}
	}
}

func (s *Server) handleInitialize(params json.RawMessage) (any, *rpcError) {
	var req InitializeRequest
	_ = json.Unmarshal(params, &req)
	return InitializeResponse{
		ProtocolVersion:   protocolVersion,
		AgentCapabilities: AgentCapabilities{LoadSession: true},
		AuthMethods:       []any{},
		AgentInfo:         &Implementation{Name: "tinycode", Title: "tinycode", Version: versionString()},
	}, nil
}

func (s *Server) handleNewSession(params json.RawMessage) (any, *rpcError) {
	var req NewSessionRequest
	_ = json.Unmarshal(params, &req)
	// The request cwd is noted but ignored: tinycode is anchored to the
	// workspace from --workdir/config for the lifetime of the process.
	sess, err := s.deps.Manager.NewSession(s.deps.State.Mode, s.deps.State.Model, s.deps.State.Workspace)
	if err != nil {
		return nil, &rpcError{Code: errInternal, Message: "create session: " + err.Error()}
	}
	s.deps.State.Clear()
	return NewSessionResponse{SessionID: sess.ID, Modes: s.modeState()}, nil
}

// handleLoadSession restores a persisted .tinycode conversation and replays it
// as session/update notifications before returning.
func (s *Server) handleLoadSession(params json.RawMessage) (any, *rpcError) {
	var req LoadSessionRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, &rpcError{Code: errInvalidParams, Message: err.Error()}
	}
	sess, err := s.deps.Manager.SwitchSession(req.SessionID)
	if err != nil {
		return nil, &rpcError{Code: errInvalidParams, Message: "session not found: " + req.SessionID}
	}
	state := s.deps.State
	state.Messages = session.LinesToMessages(s.deps.Manager.CurrentLines())
	state.Model = sess.Model
	state.Mode = sess.Mode
	s.deps.Checker.SetMode(safety.ParseMode(sess.Mode))
	s.replayLines(req.SessionID, s.deps.Manager.CurrentLines())
	return LoadSessionResponse{Modes: s.modeState()}, nil
}

// replayLines streams persisted lines back as content chunks and tool cards.
// Display-only line types (changes/compact/clear/...) carry no conversation
// payload and are skipped, mirroring LinesToMessages where they are inert.
func (s *Server) replayLines(sessionID string, lines []session.Line) {
	replaySeq := 0
	for _, line := range lines {
		switch line.Type {
		case "user":
			s.notifyChunk(sessionID, UpdateUserMessageChunk, line.Content)
		case "assistant":
			if line.Thinking != "" {
				s.notifyChunk(sessionID, UpdateAgentThoughtChunk, line.Thinking)
			}
			if line.Content != "" {
				s.notifyChunk(sessionID, UpdateAgentMessageChunk, line.Content)
			}
		case "tool":
			replaySeq++
			call := agent.ToolCall{Name: line.ToolName, Input: line.ToolInput, Output: line.ToolOutput, Succeeded: !line.Failed}
			update := s.toolUpdate(fmt.Sprintf("replay_%d", replaySeq), call)
			update.SessionUpdate = UpdateToolCall
			update.Status = callStatus(call)
			_ = s.conn.notify("session/update", sessionUpdateParams(sessionID, update))
		}
	}
}

func (s *Server) handlePrompt(params json.RawMessage) (any, *rpcError) {
	var req PromptRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, &rpcError{Code: errInvalidParams, Message: err.Error()}
	}
	cur := s.deps.Manager.Current()
	if cur == nil {
		return nil, &rpcError{Code: errInvalidParams, Message: "no active session — call session/new first"}
	}
	if req.SessionID != cur.ID {
		return nil, &rpcError{Code: errInvalidParams, Message: fmt.Sprintf("unknown session %s (active: %s)", req.SessionID, cur.ID)}
	}
	text, rpcErr := promptText(req.Prompt)
	if rpcErr != nil {
		return nil, rpcErr
	}

	// Persist the user turn first, mirroring the TUI (startAgent): the first
	// message names the session and flips it to persisted.
	_ = s.deps.Manager.AppendLine(session.Line{Type: "user", Content: text})
	if cur.Name == "" {
		_ = s.deps.Manager.RenameCurrent(truncateRunes(text, 40))
		_ = s.deps.Manager.PersistCurrent()
	}

	runCtx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cancelRun = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.cancelRun = nil
		s.mu.Unlock()
	}()

	var (
		msgMu     sync.Mutex
		msgText   strings.Builder
		thinking  strings.Builder
		needsCont bool
	)
	onTool := func(call agent.ToolCall) {
		cont := s.handleToolCall(runCtx, req.SessionID, call)
		msgMu.Lock()
		needsCont = needsCont || cont
		msgMu.Unlock()
	}
	emit := func(chunk string) error {
		switch {
		case strings.HasPrefix(chunk, agent.SubAgentEventPrefix()):
			return s.handleSubEvent(req.SessionID, chunk)
		case strings.HasPrefix(chunk, "\x00thinking:"):
			piece := strings.TrimPrefix(chunk, "\x00thinking:")
			msgMu.Lock()
			thinking.WriteString(piece)
			msgMu.Unlock()
			return s.notifyChunk(req.SessionID, UpdateAgentThoughtChunk, piece)
		default:
			msgMu.Lock()
			msgText.WriteString(chunk)
			msgMu.Unlock()
			return s.notifyChunk(req.SessionID, UpdateAgentMessageChunk, chunk)
		}
	}

	runErr := s.deps.Runner.Run(runCtx, s.deps.State, text, onTool, emit)
	// A pending write breaks the agent loop; after the permission round the
	// remaining loop is resumed with Continue (line mode's continueLoop).
	msgMu.Lock()
	cont := needsCont
	needsCont = false
	msgMu.Unlock()
	for cont && runErr == nil {
		runErr = s.deps.Runner.Continue(runCtx, s.deps.State, onTool, emit)
		msgMu.Lock()
		cont = needsCont
		needsCont = false
		msgMu.Unlock()
	}

	if runCtx.Err() == context.Canceled {
		return PromptResponse{StopReason: StopCancelled}, nil
	}
	if runErr != nil {
		_ = s.deps.Manager.AppendLine(session.Line{Type: "error", Content: runErr.Error()})
		_ = s.deps.Manager.PersistCurrent()
		return nil, &rpcError{Code: errInternal, Message: runErr.Error()}
	}
	msgMu.Lock()
	content, thought := msgText.String(), thinking.String()
	msgMu.Unlock()
	if content != "" || thought != "" {
		_ = s.deps.Manager.AppendLine(session.Line{Type: "assistant", Content: content, Thinking: thought})
	}
	_ = s.deps.Manager.PersistCurrent()
	return PromptResponse{StopReason: StopEndTurn}, nil
}

// handleToolCall maps one finished tool execution to a tool_call notification
// and the session line. When the call carries a pending write, the permission
// round resolves it inline; the returned bool asks the caller to resume the
// agent loop afterwards.
func (s *Server) handleToolCall(ctx context.Context, sessionID string, call agent.ToolCall) bool {
	s.mu.Lock()
	s.toolSeq++
	id := fmt.Sprintf("call_%d", s.toolSeq)
	s.mu.Unlock()

	if call.Pending == nil {
		update := s.toolUpdate(id, call)
		update.SessionUpdate = UpdateToolCall
		update.Status = callStatus(call)
		_ = s.conn.notify("session/update", sessionUpdateParams(sessionID, update))
		s.appendToolLine(call)
		if call.Name == "todo_write" && call.Succeeded {
			s.notifyPlan(sessionID)
		}
		return false
	}

	// Pending write: show the diff, then either apply (auto-approved branch)
	// or ask the client for permission.
	oldText := s.readOldText(call.Pending.Path)
	update := s.toolUpdate(id, call)
	update.SessionUpdate = UpdateToolCall
	update.Status = StatusPending
	update.Content = []ToolCallContent{diffContent(call.Pending.Path, oldText, call.Pending.Content)}
	_ = s.conn.notify("session/update", sessionUpdateParams(sessionID, update))

	autoApply := call.Pending.IsNew || s.deps.State.Mode == "bypass"
	if autoApply {
		return s.resolvePending(sessionID, id, call, true)
	}
	if s.requestPermission(ctx, sessionID, update) {
		return s.resolvePending(sessionID, id, call, true)
	}
	// Rejected (or the client cancelled the ask): feed the refusal back so the
	// model can react, then resume.
	if call.Pending.ToolUseID != "" {
		s.deps.State.UpdateToolResult(call.Pending.ToolUseID, "cancelled by user", false)
	}
	rejected := s.toolUpdate(id, call)
	rejected.SessionUpdate = UpdateToolCallUpdate
	rejected.Status = StatusFailed
	rejected.Content = []ToolCallContent{textContent("已取消：用户拒绝了这次修改")}
	_ = s.conn.notify("session/update", sessionUpdateParams(sessionID, rejected))
	s.appendToolLine(call)
	return true
}

// resolvePending applies (or skips) a pending write, reports the outcome and
// mirrors the tool line into the session history.
func (s *Server) resolvePending(sessionID, callID string, call agent.ToolCall, apply bool) bool {
	var applyErr error
	if apply {
		applyErr = s.deps.Applier.ApplyWrite(call.Pending.Path, call.Pending.Content)
	}
	if applyErr != nil {
		if call.Pending.ToolUseID != "" {
			s.deps.State.UpdateToolResult(call.Pending.ToolUseID, fmt.Sprintf("error: %v", applyErr), true)
		}
		update := s.toolUpdate(callID, call)
		update.SessionUpdate = UpdateToolCallUpdate
		update.Status = StatusFailed
		update.Content = []ToolCallContent{textContent("写入失败: " + applyErr.Error())}
		_ = s.conn.notify("session/update", sessionUpdateParams(sessionID, update))
	} else {
		if call.Pending.ToolUseID != "" {
			s.deps.State.UpdateToolResult(call.Pending.ToolUseID, "diff applied successfully", false)
		}
		update := s.toolUpdate(callID, call)
		update.SessionUpdate = UpdateToolCallUpdate
		update.Status = StatusCompleted
		update.Content = []ToolCallContent{textContent("已写入 " + call.Pending.Path)}
		_ = s.conn.notify("session/update", sessionUpdateParams(sessionID, update))
	}
	s.appendToolLine(call)
	return true
}

// requestPermission asks the client to approve the pending write; only an
// explicit allow option counts.
func (s *Server) requestPermission(ctx context.Context, sessionID string, toolCall ToolCallUpdate) bool {
	params := RequestPermissionRequest{
		SessionID: sessionID,
		ToolCall:  toolCall,
		Options: []PermissionOption{
			{OptionID: "allow", Name: "允许", Kind: PermAllowOnce},
			{OptionID: "reject", Name: "拒绝", Kind: PermRejectOnce},
		},
	}
	raw, err := s.conn.call(ctx, "session/request_permission", params)
	if err != nil {
		return false
	}
	var outcome PermissionOutcome
	if err := json.Unmarshal(raw, &outcome); err != nil {
		return false
	}
	return outcome.Outcome == "selected" && outcome.OptionID == "allow"
}

// handleSubEvent maps the sub-agent tunnel events onto one tool card per
// delegated run. Per-step thinking/text stays in the pane in the TUI; editors
// only see the run appear, finish or fail.
func (s *Server) handleSubEvent(sessionID, chunk string) error {
	var ev agent.SubAgentEvent
	if err := json.Unmarshal([]byte(strings.TrimPrefix(chunk, agent.SubAgentEventPrefix())), &ev); err != nil {
		return nil
	}
	switch ev.Kind {
	case "start":
		title := "子任务"
		if ev.AgentType != "" {
			title += " · " + ev.AgentType
		}
		if task := truncateRunes(ev.Task, 60); task != "" {
			title += " · " + task
		}
		_ = s.conn.notify("session/update", sessionUpdateParams(sessionID, ToolCallUpdate{
			SessionUpdate: UpdateToolCall,
			ToolCallID:    ev.ID,
			Title:         title,
			Kind:          KindOther,
			Status:        StatusInProgress,
		}))
	case "done":
		_ = s.conn.notify("session/update", sessionUpdateParams(sessionID, ToolCallUpdate{
			SessionUpdate: UpdateToolCallUpdate,
			ToolCallID:    ev.ID,
			Status:        StatusCompleted,
		}))
	case "error":
		update := ToolCallUpdate{
			SessionUpdate: UpdateToolCallUpdate,
			ToolCallID:    ev.ID,
			Status:        StatusFailed,
		}
		if ev.Text != "" {
			update.Content = []ToolCallContent{textContent(ev.Text)}
		}
		_ = s.conn.notify("session/update", sessionUpdateParams(sessionID, update))
	}
	return nil
}

// handleSetMode switches the permission mode and announces it.
func (s *Server) handleSetMode(params json.RawMessage) (any, *rpcError) {
	var req SetModeRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, &rpcError{Code: errInvalidParams, Message: err.Error()}
	}
	mode := safety.ParseMode(req.ModeID)
	found := false
	for _, m := range availableModes() {
		if m.ID == string(mode) {
			found = true
			break
		}
	}
	if !found {
		return nil, &rpcError{Code: errInvalidParams, Message: "unknown mode: " + req.ModeID}
	}
	s.deps.Checker.SetMode(mode)
	s.deps.State.Mode = string(mode)
	_ = s.deps.Manager.UpdateMode(string(mode))
	if cur := s.deps.Manager.Current(); cur != nil {
		_ = s.conn.notify("session/update", sessionUpdateParams(cur.ID, currentModeUpdate{
			SessionUpdate: UpdateCurrentMode,
			CurrentModeID: string(mode),
		}))
	}
	return struct{}{}, nil
}

// --- mapping helpers ---

// availableModes exposes tinycode's safety modes as ACP session modes.
func availableModes() []SessionMode {
	return []SessionMode{
		{ID: "read", Name: "只读", Description: "允许读取与搜索，禁止写文件"},
		{ID: "write", Name: "可写", Description: "新文件直接写入，修改已有文件需确认"},
		{ID: "plan", Name: "计划", Description: "只读分析，禁止写文件与执行命令"},
		{ID: "bypass", Name: "全放行", Description: "跳过全部权限检查"},
	}
}

func (s *Server) modeState() *SessionModeState {
	return &SessionModeState{CurrentModeID: s.deps.State.Mode, AvailableModes: availableModes()}
}

// toolKind maps tool names onto ACP tool kinds.
func toolKind(name string) string {
	switch name {
	case "read_file", "list_files":
		return KindRead
	case "grep", "glob":
		return KindSearch
	case "write_file", "edit_file", "mkdir":
		return KindEdit
	case "move":
		return KindMove
	case "delete":
		return KindDelete
	case "run_shell":
		return KindExecute
	case "webfetch":
		return KindFetch
	case "todo_write":
		return KindThink
	default:
		return KindOther
	}
}

// toolUpdate builds the shared fields of a tool card for one tool call.
func (s *Server) toolUpdate(id string, call agent.ToolCall) ToolCallUpdate {
	update := ToolCallUpdate{
		ToolCallID: id,
		Title:      toolTitle(call),
		Kind:       toolKind(call.Name),
		RawInput:   rawJSONValue(call.Input),
	}
	if call.Output != "" {
		update.RawOutput = truncateRunes(call.Output, 8<<10)
	}
	if path := inputString(call.Input, "path"); path != "" {
		update.Locations = []ToolCallLocation{{Path: path}}
	}
	return update
}

// toolTitle renders a one-line card title from the tool input.
func toolTitle(call agent.ToolCall) string {
	for _, key := range []string{"path", "command", "pattern", "url", "task", "query", "source", "destination"} {
		if v := inputString(call.Input, key); v != "" {
			return call.Name + " · " + truncateRunes(strings.SplitN(v, "\n", 2)[0], 80)
		}
	}
	if call.Input == "" {
		return call.Name
	}
	return call.Name + " · " + truncateRunes(strings.SplitN(call.Input, "\n", 2)[0], 80)
}

func callStatus(call agent.ToolCall) string {
	if call.Succeeded {
		return StatusCompleted
	}
	return StatusFailed
}

// readOldText loads the on-disk content of a file about to be modified; a nil
// return signals a new file in the ACP diff block.
func (s *Server) readOldText(path string) *string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	old := string(data)
	return &old
}

// appendToolLine mirrors the TUI/line-mode tool line so session/load and the
// TUI can both replay the conversation later.
func (s *Server) appendToolLine(call agent.ToolCall) {
	_ = s.deps.Manager.AppendLine(session.Line{
		Type:       "tool",
		ToolName:   call.Name,
		ToolInput:  call.Input,
		ToolOutput: call.Output,
		Duration:   call.Duration.String(),
		Failed:     !call.Succeeded,
	})
}

// notifyPlan publishes the todo list as an ACP plan update.
func (s *Server) notifyPlan(sessionID string) {
	items := s.deps.Todos.Items()
	entries := make([]PlanEntry, 0, len(items))
	for _, it := range items {
		status := it.Status
		if status != "pending" && status != "in_progress" && status != "completed" {
			status = "pending"
		}
		entries = append(entries, PlanEntry{Content: it.Content, Priority: "medium", Status: status})
	}
	_ = s.conn.notify("session/update", sessionUpdateParams(sessionID, planUpdate{
		SessionUpdate: UpdatePlan,
		Entries:       entries,
	}))
}

func (s *Server) notifyChunk(sessionID, kind, text string) error {
	return s.conn.notify("session/update", sessionUpdateParams(sessionID, map[string]any{
		"sessionUpdate": kind,
		"content":       ContentBlock{Type: "text", Text: text},
	}))
}

// promptText flattens the prompt content blocks into one string. Text and
// embedded resource text are supported; richer media is rejected explicitly.
func promptText(blocks []ContentBlock) (string, *rpcError) {
	var b strings.Builder
	for _, block := range blocks {
		switch block.Type {
		case "text":
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(block.Text)
		case "resource":
			if block.Resource != nil && block.Resource.Text != "" {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
				fmt.Fprintf(&b, "[引用资源 %s]\n%s", block.Resource.URI, block.Resource.Text)
			}
		case "resource_link":
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString("[引用链接 " + block.URI + "]")
		case "image", "audio":
			return "", &rpcError{Code: errInvalidParams, Message: "unsupported prompt content block: " + block.Type}
		default:
			return "", &rpcError{Code: errInvalidParams, Message: "unknown prompt content block: " + block.Type}
		}
	}
	trimmed := strings.TrimSpace(b.String())
	if trimmed == "" {
		return "", &rpcError{Code: errInvalidParams, Message: "empty prompt"}
	}
	return trimmed, nil
}

// inputString pulls one string field out of a tool input JSON blob.
func inputString(input, key string) string {
	var raw map[string]any
	if err := json.Unmarshal([]byte(input), &raw); err != nil {
		return ""
	}
	if v, ok := raw[key].(string); ok {
		return v
	}
	return ""
}

// rawJSONValue parses a tool input blob for rawInput; unparsable input rides
// along as a plain string.
func rawJSONValue(input string) any {
	if input == "" {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(input), &v); err != nil {
		return input
	}
	return v
}

func diffContent(path string, oldText *string, newText string) ToolCallContent {
	return ToolCallContent{
		Type: "diff",
		Diff: &ToolCallDiff{Path: path, OldText: oldText, NewText: newText},
	}
}

func textContent(text string) ToolCallContent {
	return ToolCallContent{Type: "content", Content: &ContentBlock{Type: "text", Text: text}}
}

func truncateRunes(s string, max int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max]) + "…"
}

func versionString() string { return types.Version }
