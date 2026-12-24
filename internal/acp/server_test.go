package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"tinycode/internal/agent"
	"tinycode/internal/safety"
	"tinycode/internal/session"
	"tinycode/internal/tools"
)

// --- stubs (mirroring the tui package's stub style) ---

type stubRunner struct {
	mu        sync.Mutex
	runFn     func(ctx context.Context, state *session.State, input string, onTool func(agent.ToolCall), emit func(string) error) error
	contFn    func(ctx context.Context, state *session.State, onTool func(agent.ToolCall), emit func(string) error) error
	continues int
}

func (r *stubRunner) Run(ctx context.Context, state *session.State, input string, onTool func(agent.ToolCall), emit func(string) error) error {
	if r.runFn == nil {
		return nil
	}
	return r.runFn(ctx, state, input, onTool, emit)
}

func (r *stubRunner) Continue(ctx context.Context, state *session.State, onTool func(agent.ToolCall), emit func(string) error) error {
	r.mu.Lock()
	r.continues++
	r.mu.Unlock()
	if r.contFn == nil {
		return nil
	}
	return r.contFn(ctx, state, onTool, emit)
}

type stubManager struct {
	mu        sync.Mutex
	current   *session.Session
	lines     []session.Line
	switched  string
	persisted int
	renamed   string
}

func (m *stubManager) NewSession(mode, model, workspace string) (*session.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.current = &session.Session{ID: "sess_1", Mode: mode, Model: model, Workspace: workspace, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	m.lines = nil
	return m.current, nil
}

func (m *stubManager) SwitchSession(id string) (*session.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil || m.current.ID != id {
		return nil, fmt.Errorf("session %s not found", id)
	}
	m.switched = id
	return m.current, nil
}

func (m *stubManager) AppendLine(line session.Line) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	line.Timestamp = time.Now()
	m.lines = append(m.lines, line)
	return nil
}

func (m *stubManager) Current() *session.Session { return m.current }

func (m *stubManager) CurrentLines() []session.Line {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]session.Line(nil), m.lines...)
}

func (m *stubManager) UpdateMode(string) error         { return nil }
func (m *stubManager) RenameCurrent(name string) error { m.renamed = name; return nil }
func (m *stubManager) PersistCurrent() error           { m.persisted++; return nil }

type stubApplier struct {
	mu      sync.Mutex
	applied [][2]string
	err     error
}

func (a *stubApplier) ApplyWrite(path, content string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.applied = append(a.applied, [2]string{path, content})
	return a.err
}

// --- harness ---

type harness struct {
	t       *testing.T
	server  *Server
	in      io.WriteCloser
	out     io.ReadCloser
	manager *stubManager
	applier *stubApplier
	state   *session.State
	checker *safety.Checker
}

func newHarness(t *testing.T, runner *stubRunner) *harness {
	t.Helper()
	manager := &stubManager{}
	applier := &stubApplier{}
	checker := safety.NewChecker("/tmp/ws", "write", nil, nil)
	state := session.NewState("write", "test-model", "/tmp/ws")
	// Seed an active session so prompt/set_mode target something.
	if _, err := manager.NewSession(state.Mode, state.Model, state.Workspace); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	serverInR, clientW := io.Pipe()
	clientR, serverW := io.Pipe()
	server := NewServer(serverInR, serverW, ServerDeps{
		Runner:  runner,
		Manager: manager,
		Applier: applier,
		Checker: checker,
		State:   state,
	})
	go server.Serve()
	return &harness{t: t, server: server, in: clientW, out: clientR, manager: manager, applier: applier, state: state, checker: checker}
}

func (h *harness) send(v any) {
	h.t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		h.t.Fatalf("marshal: %v", err)
	}
	if _, err := h.in.Write(append(data, '\n')); err != nil {
		h.t.Fatalf("write: %v", err)
	}
}

// recv reads one protocol frame; update payloads arrive as
// {"method":"session/update","params":{"update":{...}}}.
func (h *harness) recv() map[string]any {
	h.t.Helper()
	type result struct {
		line string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		line, err := bufioReadLine(h.out)
		ch <- result{line, err}
	}()
	select {
	case res := <-ch:
		if res.err != nil {
			h.t.Fatalf("read: %v", res.err)
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(res.line), &msg); err != nil {
			h.t.Fatalf("unmarshal %q: %v", res.line, err)
		}
		return msg
	case <-time.After(5 * time.Second):
		h.t.Fatal("timed out waiting for a protocol frame")
		return nil
	}
}

func bufioReadLine(r io.Reader) (string, error) {
	var b strings.Builder
	buf := make([]byte, 1)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if buf[0] == '\n' {
				return b.String(), nil
			}
			b.WriteByte(buf[0])
		}
		if err != nil {
			return b.String(), err
		}
	}
}

// nextUpdate reads frames until a session/update with the wanted variant
// arrives, skipping unrelated frames.
func (h *harness) nextUpdate(variant string) map[string]any {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		msg := h.recv()
		if msg["method"] != "session/update" {
			continue
		}
		params := msg["params"].(map[string]any)
		update := params["update"].(map[string]any)
		if update["sessionUpdate"] == variant {
			return update
		}
	}
	h.t.Fatalf("no %s update arrived", variant)
	return nil
}

// --- tests ---

func TestInitialize(t *testing.T) {
	h := newHarness(t, &stubRunner{})
	h.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1}})
	resp := h.recv()
	result := resp["result"].(map[string]any)
	if result["protocolVersion"].(float64) != protocolVersion {
		t.Fatalf("protocolVersion = %v", result["protocolVersion"])
	}
	caps := result["agentCapabilities"].(map[string]any)
	if caps["loadSession"] != true {
		t.Fatalf("loadSession capability missing: %v", caps)
	}
	if info := result["agentInfo"].(map[string]any); info["name"] != "tinycode" {
		t.Fatalf("agentInfo = %v", info)
	}
}

func TestNewSessionResetsState(t *testing.T) {
	h := newHarness(t, &stubRunner{})
	h.state.Append("assistant", "stale")
	h.send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": map[string]any{"cwd": "/tmp/other"}})
	resp := h.recv()
	result := resp["result"].(map[string]any)
	if result["sessionId"] != "sess_1" {
		t.Fatalf("sessionId = %v", result["sessionId"])
	}
	modes := result["modes"].(map[string]any)
	available := modes["availableModes"].([]any)
	if len(available) != 4 {
		t.Fatalf("expected 4 modes, got %d", len(available))
	}
	if modes["currentModeId"] != "write" {
		t.Fatalf("currentModeId = %v", modes["currentModeId"])
	}
	if len(h.state.Messages) != 0 {
		t.Fatalf("state not cleared: %d messages", len(h.state.Messages))
	}
}

func TestPromptStreamsChunks(t *testing.T) {
	runner := &stubRunner{runFn: func(ctx context.Context, state *session.State, input string, onTool func(agent.ToolCall), emit func(string) error) error {
		if input != "你好" {
			t.Errorf("input = %q", input)
		}
		if err := emit("\x00thinking:推理片段"); err != nil {
			return err
		}
		return emit("回答文本")
	}}
	h := newHarness(t, runner)
	h.send(map[string]any{"jsonrpc": "2.0", "id": 3, "method": "session/prompt", "params": map[string]any{
		"sessionId": "sess_1",
		"prompt":    []map[string]any{{"type": "text", "text": "你好"}},
	}})
	if upd := h.nextUpdate(UpdateAgentThoughtChunk); upd["content"].(map[string]any)["text"] != "推理片段" {
		t.Fatalf("thought chunk = %v", upd)
	}
	if upd := h.nextUpdate(UpdateAgentMessageChunk); upd["content"].(map[string]any)["text"] != "回答文本" {
		t.Fatalf("message chunk = %v", upd)
	}
	resp := h.recv()
	if stop := resp["result"].(map[string]any)["stopReason"]; stop != StopEndTurn {
		t.Fatalf("stopReason = %v", stop)
	}
	// Persistence: user line + assistant line with thinking.
	lines := h.manager.CurrentLines()
	if len(lines) != 2 || lines[0].Type != "user" || lines[1].Type != "assistant" {
		t.Fatalf("lines = %+v", lines)
	}
	if lines[1].Thinking != "推理片段" || lines[1].Content != "回答文本" {
		t.Fatalf("assistant line = %+v", lines[1])
	}
}

func TestPromptToolCallAndPlan(t *testing.T) {
	runner := &stubRunner{runFn: func(ctx context.Context, state *session.State, input string, onTool func(agent.ToolCall), emit func(string) error) error {
		onTool(agent.ToolCall{Name: "grep", Input: `{"pattern":"todo"}`, Output: "match", Succeeded: true})
		return nil
	}}
	h := newHarness(t, runner)
	h.send(map[string]any{"jsonrpc": "2.0", "id": 4, "method": "session/prompt", "params": map[string]any{
		"sessionId": "sess_1",
		"prompt":    []map[string]any{{"type": "text", "text": "找一下 todo"}},
	}})
	upd := h.nextUpdate(UpdateToolCall)
	if upd["kind"] != KindSearch || upd["status"] != StatusCompleted {
		t.Fatalf("tool_call = %v", upd)
	}
	if upd["title"] != "grep · todo" {
		t.Fatalf("title = %v", upd["title"])
	}
	// grep has no path key, so no location is claimed.
	if _, hasLocs := upd["locations"]; hasLocs {
		t.Fatalf("unexpected locations: %v", upd["locations"])
	}
	resp := h.recv() // final result
	if stop := resp["result"].(map[string]any)["stopReason"]; stop != StopEndTurn {
		t.Fatalf("stopReason = %v", stop)
	}
	lines := h.manager.CurrentLines()
	if len(lines) != 2 || lines[1].Type != "tool" || lines[1].ToolName != "grep" {
		t.Fatalf("tool line missing: %+v", lines)
	}
}

func TestPendingWritePermissionAllow(t *testing.T) {
	var continued bool
	runner := &stubRunner{
		runFn: func(ctx context.Context, state *session.State, input string, onTool func(agent.ToolCall), emit func(string) error) error {
			onTool(agent.ToolCall{
				Name: "edit_file", Input: `{"path":"/tmp/ws/a.txt"}`, Succeeded: true,
				Pending: &tools.PendingWrite{ToolUseID: "tu_1", Path: "/tmp/ws/a.txt", Content: "new"},
			})
			return nil
		},
		contFn: func(ctx context.Context, state *session.State, onTool func(agent.ToolCall), emit func(string) error) error {
			continued = true
			return emit("改完了")
		},
	}
	h := newHarness(t, runner)
	h.send(map[string]any{"jsonrpc": "2.0", "id": 5, "method": "session/prompt", "params": map[string]any{
		"sessionId": "sess_1",
		"prompt":    []map[string]any{{"type": "text", "text": "改一下 a.txt"}},
	}})
	upd := h.nextUpdate(UpdateToolCall)
	if upd["status"] != StatusPending {
		t.Fatalf("expected pending tool_call, got %v", upd)
	}
	diff := upd["content"].([]any)[0].(map[string]any)["diff"].(map[string]any)
	if diff["path"] != "/tmp/ws/a.txt" || diff["newText"] != "new" {
		t.Fatalf("diff = %v", diff)
	}
	// The pending card is followed by the permission ask; answer it inline
	// (the test plays the client role, all reads stay on this goroutine).
	msg := h.recv()
	if msg["method"] != "session/request_permission" {
		t.Fatalf("expected permission request, got %v", msg["method"])
	}
	h.send(map[string]any{"jsonrpc": "2.0", "id": msg["id"], "result": map[string]any{"outcome": "selected", "optionId": "allow"}})

	if upd2 := h.nextUpdate(UpdateToolCallUpdate); upd2["status"] != StatusCompleted {
		t.Fatalf("expected completed update, got %v", upd2)
	}
	if upd := h.nextUpdate(UpdateAgentMessageChunk); upd["content"].(map[string]any)["text"] != "改完了" {
		t.Fatalf("continue chunk = %v", upd)
	}
	resp := h.recv()
	if stop := resp["result"].(map[string]any)["stopReason"]; stop != StopEndTurn {
		t.Fatalf("stopReason = %v", stop)
	}
	if !continued {
		t.Fatal("Continue was not invoked after the permission round")
	}
	if applied := h.applier.applied; len(applied) != 1 || applied[0][0] != "/tmp/ws/a.txt" {
		t.Fatalf("applied = %v", h.applier.applied)
	}
}

func TestPendingWritePermissionReject(t *testing.T) {
	var continued bool
	runner := &stubRunner{
		runFn: func(ctx context.Context, state *session.State, input string, onTool func(agent.ToolCall), emit func(string) error) error {
			onTool(agent.ToolCall{
				Name: "edit_file", Input: `{"path":"/tmp/ws/a.txt"}`, Succeeded: true,
				Pending: &tools.PendingWrite{ToolUseID: "tu_1", Path: "/tmp/ws/a.txt", Content: "new"},
			})
			return nil
		},
		contFn: func(ctx context.Context, state *session.State, onTool func(agent.ToolCall), emit func(string) error) error {
			continued = true
			return nil
		},
	}
	h := newHarness(t, runner)
	h.send(map[string]any{"jsonrpc": "2.0", "id": 6, "method": "session/prompt", "params": map[string]any{
		"sessionId": "sess_1",
		"prompt":    []map[string]any{{"type": "text", "text": "改一下"}},
	}})
	h.nextUpdate(UpdateToolCall) // pending
	msg := h.recv()
	if msg["method"] != "session/request_permission" {
		t.Fatalf("expected permission request, got %v", msg["method"])
	}
	h.send(map[string]any{"jsonrpc": "2.0", "id": msg["id"], "result": map[string]any{"outcome": "selected", "optionId": "reject"}})

	if upd := h.nextUpdate(UpdateToolCallUpdate); upd["status"] != StatusFailed {
		t.Fatalf("expected failed update, got %v", upd)
	}
	resp := h.recv()
	if _, hasErr := resp["error"]; hasErr {
		t.Fatalf("unexpected error: %v", resp["error"])
	}
	if len(h.applier.applied) != 0 {
		t.Fatalf("rejected write must not be applied: %v", h.applier.applied)
	}
	if !continued {
		t.Fatal("rejected write should still resume the loop")
	}
}

func TestSetMode(t *testing.T) {
	h := newHarness(t, &stubRunner{})
	h.send(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "session/set_mode", "params": map[string]any{"sessionId": "sess_1", "modeId": "bypass"}})
	upd := h.nextUpdate(UpdateCurrentMode)
	if upd["currentModeId"] != "bypass" {
		t.Fatalf("mode update = %v", upd)
	}
	resp := h.recv()
	if _, hasErr := resp["error"]; hasErr {
		t.Fatalf("unexpected error: %v", resp["error"])
	}
	if h.checker.Mode != safety.ModeBypass {
		t.Fatalf("checker mode = %s", h.checker.Mode)
	}
	if h.state.Mode != "bypass" {
		t.Fatalf("state mode = %s", h.state.Mode)
	}
}

func TestLoadSessionReplaysLines(t *testing.T) {
	runner := &stubRunner{}
	h := newHarness(t, runner)
	h.manager.AppendLine(session.Line{Type: "user", Content: "早"})
	h.manager.AppendLine(session.Line{Type: "assistant", Content: "好", Thinking: "想想"})
	h.manager.AppendLine(session.Line{Type: "tool", ToolName: "grep", ToolInput: `{"pattern":"x"}`, ToolOutput: "hit", Failed: false})
	h.send(map[string]any{"jsonrpc": "2.0", "id": 8, "method": "session/load", "params": map[string]any{"sessionId": "sess_1", "cwd": "/tmp/ws"}})
	if upd := h.nextUpdate(UpdateUserMessageChunk); upd["content"].(map[string]any)["text"] != "早" {
		t.Fatalf("user replay = %v", upd)
	}
	if upd := h.nextUpdate(UpdateAgentThoughtChunk); upd["content"].(map[string]any)["text"] != "想想" {
		t.Fatalf("thought replay = %v", upd)
	}
	if upd := h.nextUpdate(UpdateAgentMessageChunk); upd["content"].(map[string]any)["text"] != "好" {
		t.Fatalf("message replay = %v", upd)
	}
	if upd := h.nextUpdate(UpdateToolCall); upd["status"] != StatusCompleted || upd["kind"] != KindSearch {
		t.Fatalf("tool replay = %v", upd)
	}
	resp := h.recv()
	if _, hasErr := resp["error"]; hasErr {
		t.Fatalf("load failed: %v", resp["error"])
	}
	if len(h.state.Messages) == 0 {
		t.Fatal("state.Messages not rebuilt from lines")
	}
}

func TestPromptCancel(t *testing.T) {
	runner := &stubRunner{runFn: func(ctx context.Context, state *session.State, input string, onTool func(agent.ToolCall), emit func(string) error) error {
		emit("开始")
		<-ctx.Done()
		return ctx.Err()
	}}
	h := newHarness(t, runner)
	h.send(map[string]any{"jsonrpc": "2.0", "id": 9, "method": "session/prompt", "params": map[string]any{
		"sessionId": "sess_1",
		"prompt":    []map[string]any{{"type": "text", "text": "长任务"}},
	}})
	h.nextUpdate(UpdateAgentMessageChunk)
	h.send(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": "sess_1"}})
	resp := h.recv()
	if stop := resp["result"].(map[string]any)["stopReason"]; stop != StopCancelled {
		t.Fatalf("stopReason = %v", stop)
	}
}

func TestPromptRejectsMediaBlocks(t *testing.T) {
	h := newHarness(t, &stubRunner{})
	h.send(map[string]any{"jsonrpc": "2.0", "id": 10, "method": "session/prompt", "params": map[string]any{
		"sessionId": "sess_1",
		"prompt":    []map[string]any{{"type": "image", "data": "…"}},
	}})
	resp := h.recv()
	errObj := resp["error"].(map[string]any)
	if errObj["code"].(float64) != errInvalidParams {
		t.Fatalf("expected -32602, got %v", errObj)
	}
}

func TestPromptUnknownSession(t *testing.T) {
	h := newHarness(t, &stubRunner{})
	h.send(map[string]any{"jsonrpc": "2.0", "id": 11, "method": "session/prompt", "params": map[string]any{
		"sessionId": "sess_other",
		"prompt":    []map[string]any{{"type": "text", "text": "hi"}},
	}})
	resp := h.recv()
	if _, hasErr := resp["error"]; !hasErr {
		t.Fatalf("expected error for unknown session, got %v", resp)
	}
}

func TestSubAgentEvents(t *testing.T) {
	runner := &stubRunner{runFn: func(ctx context.Context, state *session.State, input string, onTool func(agent.ToolCall), emit func(string) error) error {
		ev := agent.SubAgentEvent{ID: "sub-1", Kind: "start", Task: "查资料", AgentType: "Explore"}
		data, _ := json.Marshal(ev)
		_ = emit(agent.SubAgentEventPrefix() + string(data))
		return nil
	}}
	h := newHarness(t, runner)
	h.send(map[string]any{"jsonrpc": "2.0", "id": 12, "method": "session/prompt", "params": map[string]any{
		"sessionId": "sess_1",
		"prompt":    []map[string]any{{"type": "text", "text": "派个任务"}},
	}})
	upd := h.nextUpdate(UpdateToolCall)
	if upd["toolCallId"] != "sub-1" || upd["status"] != StatusInProgress || upd["kind"] != KindOther {
		t.Fatalf("sub-agent tool_call = %v", upd)
	}
	if !strings.Contains(upd["title"].(string), "Explore") {
		t.Fatalf("title = %v", upd["title"])
	}
	h.recv()
}
