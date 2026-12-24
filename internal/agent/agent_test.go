package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"tinycode/internal/config"
	"tinycode/internal/llm"
	"tinycode/internal/logger"
	"tinycode/internal/safety"
	"tinycode/internal/session"
	"tinycode/internal/skill"
	"tinycode/internal/tools"
)

// scriptedClient replays pre-built responses in order and records requests.
// When subResponses is non-empty, requests carrying the sub-agent persona are
// served from that queue — needed by background-dispatch tests where the
// sub-agent loop streams concurrently with the parent loop. subPrompt
// overrides which system prompt marks a request as a sub-agent (typed agents
// run with their own definition prompt).
type scriptedClient struct {
	mu           sync.Mutex
	responses    []*llm.StreamResponse
	subResponses []*llm.StreamResponse
	subPrompt    string
	calls        []llm.Request
	parentN      int
	subN         int
}

func (c *scriptedClient) Stream(ctx context.Context, req llm.Request, handler func(llm.Event) error) (*llm.StreamResponse, error) {
	c.mu.Lock()
	c.calls = append(c.calls, req)
	subPrompt := c.subPrompt
	if subPrompt == "" {
		subPrompt = SubAgentSystemPrompt
	}
	sub := req.SystemPrompt == subPrompt && len(c.subResponses) > 0
	n := &c.parentN
	queue := c.responses
	if sub {
		n = &c.subN
		queue = c.subResponses
	}
	i := *n
	*n++
	if i >= len(queue) {
		c.mu.Unlock()
		return nil, context.Canceled
	}
	resp := queue[i]
	c.mu.Unlock()
	return resp, nil
}

// callsSnapshot copies the recorded requests (thread-safe for assertions).
func (c *scriptedClient) callsSnapshot() []llm.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]llm.Request(nil), c.calls...)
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
		{ToolCalls: []llm.ToolCallEvent{{ID: "call-1", Name: "sub_agent", Input: `{"task":"find the answer","run_in_background":"false"}`}}},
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
	calls := client.callsSnapshot()
	if calls[0].SystemPrompt != config.DefaultSystemPrompt {
		t.Fatalf("expected default system prompt on parent request, got %q", calls[0].SystemPrompt)
	}
	subReq := calls[1]
	if subReq.SystemPrompt != SubAgentSystemPrompt {
		t.Fatalf("expected sub-agent system prompt, got %q", subReq.SystemPrompt)
	}
	names := toolNames(subReq.Tools)
	for _, banned := range []string{"sub_agent", "task_output", "write_file", "edit_file"} {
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

// TestSubAgentBackgroundDispatchCollectsWithTaskOutput covers the default
// async path: sub_agent returns a dispatch notice at once, the parent loop
// keeps running, and task_output blocks until the report is ready.
func TestSubAgentBackgroundDispatchCollectsWithTaskOutput(t *testing.T) {
	ag, client, state := newTestAgent(t, []*llm.StreamResponse{
		{ToolCalls: []llm.ToolCallEvent{{ID: "call-1", Name: "sub_agent", Input: `{"task":"find the answer"}`}}},
		{ToolCalls: []llm.ToolCallEvent{{ID: "call-2", Name: "task_output", Input: `{}`}}},
		{TextContent: "done"},
	}, nil)
	client.subResponses = []*llm.StreamResponse{
		{TextContent: "sub report: the answer is 42"},
	}

	err := ag.Run(context.Background(), state, "delegate the search", nil, func(string) error { return nil })
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	dispatch := toolResultContent(state, "call-1")
	if !strings.Contains(dispatch, "background") || !strings.Contains(dispatch, "sub-") {
		t.Fatalf("dispatch result should announce the background task, got %q", dispatch)
	}
	collected := toolResultContent(state, "call-2")
	if !strings.Contains(collected, "the answer is 42") {
		t.Fatalf("task_output should return the finished report, got %q", collected)
	}
	last := state.Messages[len(state.Messages)-1]
	if last.Role != "assistant" || last.Content != "done" {
		t.Fatalf("expected final assistant message 'done', got role=%s content=%q", last.Role, last.Content)
	}

	// The sub-agent request still carries the read-only persona/toolset.
	calls := client.callsSnapshot()
	if len(calls) < 2 {
		t.Fatalf("expected parent + sub-agent requests, got %d", len(calls))
	}
	var subReq *llm.Request
	for i := range calls {
		if calls[i].SystemPrompt == SubAgentSystemPrompt {
			subReq = &calls[i]
			break
		}
	}
	if subReq == nil {
		t.Fatal("no sub-agent request recorded")
	}
	names := toolNames(subReq.Tools)
	for _, banned := range []string{"sub_agent", "task_output"} {
		if contains(names, banned) {
			t.Fatalf("sub-agent toolset must not contain %s", banned)
		}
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

func TestResolveSubAgentDef(t *testing.T) {
	ag, _, _ := newTestAgent(t, nil, nil)
	ag.deps.AgentDefs = func() []config.AgentDef {
		return []config.AgentDef{
			{Name: "explore", Prompt: "explore prompt", Tools: []string{"read_file", "grep", "write_file", "sub_agent"}},
			{Name: "reader", Prompt: "reader prompt", Model: "typed-model"},
		}
	}
	def, ok := ag.resolveSubAgentDef("explore")
	if !ok || def.Prompt != "explore prompt" {
		t.Fatalf("expected the explore definition, got ok=%v def=%+v", ok, def)
	}
	// Unknown / empty types fall back to the built-in default sub-agent.
	if _, ok := ag.resolveSubAgentDef("nope"); ok {
		t.Fatal("unknown type must not resolve")
	}
	if _, ok := ag.resolveSubAgentDef(""); ok {
		t.Fatal("empty type must not resolve")
	}
}

func TestSubAgentToolWhitelistDropsForbiddenTools(t *testing.T) {
	ag, _, _ := newTestAgent(t, nil, nil)
	whitelisted := ag.deps.Registry.
		With("read_file", "grep", "write_file", "sub_agent", "task_output").
		Without("sub_agent", "task_output", "write_file", "edit_file", "mkdir", "move", "delete").All()
	names := make([]string, 0, len(whitelisted))
	for _, tl := range whitelisted {
		names = append(names, tl.Name())
	}
	for _, banned := range []string{"sub_agent", "task_output", "write_file"} {
		if contains(names, banned) {
			t.Fatalf("whitelisted toolset must still drop %s, got %v", banned, names)
		}
	}
	for _, want := range []string{"read_file", "grep"} {
		if !contains(names, want) {
			t.Fatalf("whitelisted toolset missing %s, got %v", want, names)
		}
	}
}

func TestSubAgentTypeDelegationUsesDefinition(t *testing.T) {
	ag, client, state := newTestAgent(t, []*llm.StreamResponse{
		{ToolCalls: []llm.ToolCallEvent{{ID: "call-1", Name: "sub_agent", Input: `{"task":"scan tree","subagent_type":"reader","run_in_background":"false"}`}}},
		{TextContent: "done"},
	}, nil)
	client.subPrompt = "reader prompt"
	client.subResponses = []*llm.StreamResponse{{TextContent: "typed report"}}
	ag.deps.AgentDefs = func() []config.AgentDef {
		return []config.AgentDef{
			{Name: "reader", Prompt: "reader prompt", Model: "typed-model"},
		}
	}

	err := ag.Run(context.Background(), state, "delegate typed", nil, func(string) error { return nil })
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if got := toolResultContent(state, "call-1"); got != "typed report" {
		t.Fatalf("expected typed sub-agent report, got %q", got)
	}
	calls := client.callsSnapshot()
	if len(calls) < 2 {
		t.Fatalf("expected parent + sub-agent requests, got %d", len(calls))
	}
	subReq := calls[1]
	if subReq.SystemPrompt != "reader prompt" {
		t.Fatalf("expected definition prompt, got %q", subReq.SystemPrompt)
	}
	if subReq.Model != "typed-model" {
		t.Fatalf("expected definition model, got %q", subReq.Model)
	}
}

func TestExpandMentionsQuotesFiles(t *testing.T) {
	ag, _, _ := newTestAgent(t, nil, nil)
	root := ag.deps.Files.Workspace()
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("hello mention"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := ag.expandMentions("看看 @note.txt 再说")
	if !strings.Contains(out, "看看 @note.txt 再说") {
		t.Fatalf("original text should be preserved: %q", out)
	}
	if !strings.Contains(out, "[引用文件 note.txt]") || !strings.Contains(out, "hello mention") {
		t.Fatalf("file content not injected: %q", out)
	}

	// Manual tool words are not treated as file mentions.
	if got := ag.expandMentions("@read note.txt"); strings.Contains(got, "[引用文件") {
		t.Fatalf("manual tool word must not expand: %q", got)
	}

	// Missing files get an inline note instead of a hard failure.
	out = ag.expandMentions("看看 @missing.txt")
	if !strings.Contains(out, "读取失败") {
		t.Fatalf("missing file should note the failure: %q", out)
	}
}

func TestExpandSkillMentionsQuotesSkill(t *testing.T) {
	ag, _, _ := newTestAgent(t, nil, nil)
	root := ag.deps.Files.Workspace()
	dir := filepath.Join(root, ".tinycode", "skills", "pdf-export")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: pdf-export\ndescription: 把文档导出为 PDF\n---\n使用 pdftotext 提取文本\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// $ 与 ¥ 都能引用技能，原文本保留，技能正文追加到消息末尾
	for _, input := range []string{"帮我用 $pdf-export 处理", "帮我用 ¥pdf-export 处理"} {
		out := ag.expandSkillMentions(input, input)
		if !strings.HasPrefix(out, input) {
			t.Fatalf("original text should be preserved: %q", out)
		}
		if !strings.Contains(out, "[引用技能 pdf-export]") || !strings.Contains(out, "使用 pdftotext 提取文本") {
			t.Fatalf("skill body not injected: %q", out)
		}
		if !strings.Contains(out, "[/引用技能]") {
			t.Fatalf("skill block not closed: %q", out)
		}
	}

	// 同一技能只展开一次
	dup := ag.expandSkillMentions("$pdf-export 和 $pdf-export", "$pdf-export 和 $pdf-export")
	if n := strings.Count(dup, "[引用技能 pdf-export]"); n != 1 {
		t.Fatalf("skill expanded %d times, want 1", n)
	}

	// 不存在的名字（如金额 $100）原样保留，不追加任何错误块
	out := ag.expandSkillMentions("价格 $100 和 ¥200", "价格 $100 和 ¥200")
	if out != "价格 $100 和 ¥200" {
		t.Fatalf("unknown tokens should be untouched: %q", out)
	}
}

func TestRunWithAttachmentsSendsImageAndPastedText(t *testing.T) {
	ag, client, state := newTestAgent(t, []*llm.StreamResponse{{TextContent: "done"}}, nil)
	root := state.Workspace
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("file body"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ".tinycode", "attachments")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(dir, "shot.png")
	imgBytes := []byte("\x89PNG\r\n\x1a\npixels")
	if err := os.WriteFile(imgPath, imgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	pasted := "[Pasted text #1 +2 lines]\nline one\n@note.txt inside paste\n[/Pasted text #1]"
	att := Attachments{
		PastedText: pasted,
		Images:     []session.ImageAttachment{{Name: "Image #1", MediaType: "image/png", Path: imgPath}},
	}
	if err := ag.RunWithAttachments(context.Background(), state, "看看 @note.txt", att, nil, func(string) error { return nil }); err != nil {
		t.Fatalf("RunWithAttachments returned error: %v", err)
	}

	if len(state.Messages) == 0 {
		t.Fatal("no user message appended")
	}
	userMsg := state.Messages[0]
	if !strings.Contains(userMsg.Content, "[引用文件 note.txt]") || !strings.Contains(userMsg.Content, "file body") {
		t.Fatalf("mention not expanded: %q", userMsg.Content)
	}
	// Pasted text is appended verbatim and its @token is not expanded.
	if strings.Count(userMsg.Content, "[引用文件 note.txt]") != 1 {
		t.Fatalf("pasted text must not be scanned for mentions: %q", userMsg.Content)
	}
	if !strings.Contains(userMsg.Content, pasted) {
		t.Fatalf("pasted text missing from user message: %q", userMsg.Content)
	}
	if len(userMsg.Images) != 1 || userMsg.Images[0].MediaType != "image/png" ||
		userMsg.Images[0].Data != base64.StdEncoding.EncodeToString(imgBytes) {
		t.Fatalf("image attachment not hydrated: %+v", userMsg.Images)
	}

	calls := client.callsSnapshot()
	if len(calls) == 0 || len(calls[0].Messages) == 0 {
		t.Fatalf("expected a request with messages, got %+v", calls)
	}
	first := calls[0].Messages[0]
	var foundImage bool
	for _, block := range first.Content {
		if block.Type == "image" && block.MediaType == "image/png" && block.Data == base64.StdEncoding.EncodeToString(imgBytes) {
			foundImage = true
		}
	}
	if !foundImage {
		t.Fatalf("request missing image content block: %+v", first.Content)
	}
}

func TestIsManualToolInput(t *testing.T) {
	for _, in := range []string{"!git status", "@read a.txt", "@list", "@write a|b"} {
		if !isManualToolInput(in) {
			t.Fatalf("%q should be a manual tool input", in)
		}
	}
	for _, in := range []string{"看看 @a.txt 的内容", "hello", "@a.txt alone"} {
		if isManualToolInput(in) {
			t.Fatalf("%q should not be a manual tool input", in)
		}
	}
}
