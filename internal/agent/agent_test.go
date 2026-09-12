package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tiny-code/internal/config"
	"tiny-code/internal/llm"
	"tiny-code/internal/logger"
	"tiny-code/internal/safety"
	"tiny-code/internal/session"
	"tiny-code/internal/skill"
	"tiny-code/internal/tools"
)

// scriptedClient replays pre-built responses in order and records requests.
type scriptedClient struct {
	responses []*llm.StreamResponse
	calls     []llm.Request
}

func (c *scriptedClient) Stream(ctx context.Context, req llm.Request, handler func(llm.Event) error) (*llm.StreamResponse, error) {
	c.calls = append(c.calls, req)
	if len(c.calls) > len(c.responses) {
		return nil, context.Canceled
	}
	return c.responses[len(c.calls)-1], nil
}

func newTestAgent(t *testing.T, responses []*llm.StreamResponse, systemPrompt func() string) (*Agent, *scriptedClient, *session.State) {
	t.Helper()
	root := t.TempDir()
	logr, err := logger.New(root, false)
	if err != nil {
		t.Fatalf("logger.New: %v", err)
	}
	checker := safety.NewChecker(root, "read", nil, nil)
	files := tools.NewFileTool(checker)
	shell := tools.NewShellTool(checker, 5)
	sub := tools.NewSubAgentTool(files)
	registry := tools.NewRegistry(files, shell, sub, &tools.TodoStore{})
	client := &scriptedClient{responses: responses}
	ag := New(Dependencies{
		Client:       client,
		Files:        files,
		Shell:        shell,
		SubAgent:     sub,
		Registry:     registry,
		Logger:       logr,
		SystemPrompt: systemPrompt,
		MaxTokens:    100,
		Temperature:  0.2,
	})
	state := session.NewState("read", "test-model", root)
	return ag, client, state
}

func toolResultContent(state *session.State, toolUseID string) string {
	for i := len(state.Messages) - 1; i >= 0; i-- {
		msg := state.Messages[i]
		if msg.ToolResult != nil && msg.ToolResult.ToolUseID == toolUseID {
			return msg.ToolResult.Content
		}
	}
	return ""
}

func toolNames(defs []llm.ToolDef) []string {
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Name)
	}
	return names
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func TestSubAgentDelegationRunsIsolatedLoop(t *testing.T) {
	ag, client, state := newTestAgent(t, []*llm.StreamResponse{
		{ToolCalls: []llm.ToolCallEvent{{ID: "call-1", Name: "sub_agent", Input: `{"task":"find the answer"}`}}},
		{TextContent: "sub report: the answer is 42"},
		{TextContent: "done"},
	}, nil)

	err := ag.Run(context.Background(), state, "delegate the search", nil, func(string) error { return nil })
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	if got := toolResultContent(state, "call-1"); got != "sub report: the answer is 42" {
		t.Fatalf("expected sub-agent report as tool result, got %q", got)
	}
	last := state.Messages[len(state.Messages)-1]
	if last.Role != "assistant" || last.Content != "done" {
		t.Fatalf("expected final assistant message 'done', got role=%s content=%q", last.Role, last.Content)
	}

	// Parent request uses the default persona; sub-agent request uses the
	// sub-agent persona and a reduced read-only toolset.
	if client.calls[0].SystemPrompt != config.DefaultSystemPrompt {
		t.Fatalf("expected default system prompt on parent request, got %q", client.calls[0].SystemPrompt)
	}
	subReq := client.calls[1]
	if subReq.SystemPrompt != SubAgentSystemPrompt {
		t.Fatalf("expected sub-agent system prompt, got %q", subReq.SystemPrompt)
	}
	names := toolNames(subReq.Tools)
	for _, banned := range []string{"sub_agent", "write_file", "edit_file"} {
		if contains(names, banned) {
			t.Fatalf("sub-agent toolset must not contain %s, got %v", banned, names)
		}
	}
	for _, want := range []string{"list_files", "read_file", "grep", "glob"} {
		if !contains(names, want) {
			t.Fatalf("sub-agent toolset missing %s, got %v", want, names)
		}
	}
	// The sub-agent gets the delegated task as its own user message.
	if len(subReq.Messages) == 0 || subReq.Messages[0].Role != "user" {
		t.Fatalf("expected sub-agent to start from the delegated task, got %d messages", len(subReq.Messages))
	}
}

func TestSystemPromptSwitchTakesEffectNextRun(t *testing.T) {
	persona := "first persona"
	ag, client, state := newTestAgent(t, []*llm.StreamResponse{
		{TextContent: "ok"},
		{TextContent: "ok again"},
	}, func() string { return persona })

	if err := ag.Run(context.Background(), state, "hi", nil, func(string) error { return nil }); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if client.calls[0].SystemPrompt != "first persona" {
		t.Fatalf("expected custom persona prompt, got %q", client.calls[0].SystemPrompt)
	}

	// Switching the persona is picked up on the next run without restart.
	persona = "second persona"
	state2 := session.NewState("read", state.Model, state.Workspace)
	if err := ag.Run(context.Background(), state2, "hi again", nil, func(string) error { return nil }); err != nil {
		t.Fatalf("second Run returned error: %v", err)
	}
	if client.calls[1].SystemPrompt != "second persona" {
		t.Fatalf("expected switched persona prompt, got %q", client.calls[1].SystemPrompt)
	}
}

// rawRecordingTool implements RawInputTool and records the raw input.
type rawRecordingTool struct {
	tools.Tool
	rawInputs []string
}

func (t *rawRecordingTool) Name() string        { return "mcp__fake__echo" }
func (t *rawRecordingTool) Description() string { return "records raw input" }
func (t *rawRecordingTool) Parameters() tools.ToolParams {
	return tools.ToolParams{Schema: json.RawMessage(`{"type":"object","properties":{"payload":{"type":"object"}}}`)}
}
func (t *rawRecordingTool) Execute(ctx context.Context, input map[string]string) (tools.ToolResult, error) {
	return tools.ToolResult{Output: "flat path used"}, nil
}
func (t *rawRecordingTool) ExecuteRaw(ctx context.Context, rawInput string) (tools.ToolResult, error) {
	t.rawInputs = append(t.rawInputs, rawInput)
	return tools.ToolResult{Output: "raw path used: " + rawInput}, nil
}

func TestRawInputToolReceivesRawJSON(t *testing.T) {
	ag, _, state := newTestAgent(t, []*llm.StreamResponse{
		{ToolCalls: []llm.ToolCallEvent{{ID: "call-raw", Name: "mcp__fake__echo", Input: `{"payload":{"nested":[1,{"k":"v"}]}}`}}},
		{TextContent: "done"},
	}, nil)
	raw := &rawRecordingTool{}
	ag.deps.Registry.AddTool(raw)

	if err := ag.Run(context.Background(), state, "call the mcp tool", nil, func(string) error { return nil }); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if len(raw.rawInputs) != 1 {
		t.Fatalf("ExecuteRaw called %d times, want 1", len(raw.rawInputs))
	}
	if raw.rawInputs[0] != `{"payload":{"nested":[1,{"k":"v"}]}}` {
		t.Errorf("raw input = %q, want nested JSON preserved", raw.rawInputs[0])
	}
	if got := toolResultContent(state, "call-raw"); got != `raw path used: {"payload":{"nested":[1,{"k":"v"}]}}` {
		t.Errorf("tool result = %q", got)
	}
}

func TestSkillToolDefAppearsWhenSkillsExist(t *testing.T) {
	ag, client, state := newTestAgent(t, []*llm.StreamResponse{
		{ToolCalls: []llm.ToolCallEvent{{ID: "call-s", Name: "skill", Input: `{"name":"alpha"}`}}},
		{TextContent: "done"},
	}, nil)
	skillRoot := t.TempDir()
	skillDir := filepath.Join(skillRoot, ".tinycode", "skills", "alpha")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: alpha\ndescription: test skill\n---\nalpha instructions"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	ag.deps.Registry.AddTool(&tools.SkillTool{Workspace: skillRoot, Skills: func() []skill.Skill { return skill.Discover(skillRoot) }})

	if err := ag.Run(context.Background(), state, "use the alpha skill", nil, func(string) error { return nil }); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	names := toolNames(client.calls[0].Tools)
	if !contains(names, "skill") {
		t.Fatalf("skill tool missing from defs: %v", names)
	}
	if got := toolResultContent(state, "call-s"); !strings.Contains(got, "alpha instructions") {
		t.Errorf("skill tool result = %q", got)
	}
}
