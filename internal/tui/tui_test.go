package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tinycode/internal/agent"
	"tinycode/internal/config"
	"tinycode/internal/session"
	"tinycode/internal/slash"
	"tinycode/internal/tools"
)

type stubRunner struct{}

func (s stubRunner) Run(ctx context.Context, state *session.State, input string, onTool func(agent.ToolCall), emit func(string) error) error {
	_ = ctx
	_ = state
	if strings.HasPrefix(input, "@write ") {
		pending := &tools.PendingWrite{Path: filepath.Join(state.Workspace, "demo.txt"), Content: "updated\n", Diff: "--- demo\n+++ demo\n-up\n+updated\n"}
		onTool(agent.ToolCall{Name: "write_file", Pending: pending})
		return nil
	}
	return emit("ok")
}

func (s stubRunner) Continue(ctx context.Context, state *session.State, onTool func(agent.ToolCall), emit func(string) error) error {
	_ = ctx
	_ = state
	_ = onTool
	return emit("continued")
}

func (s stubRunner) Compact(ctx context.Context, state *session.State) (string, error) {
	_ = ctx
	if len(state.Messages) == 0 {
		return "", fmt.Errorf("nothing to compact: the conversation is empty")
	}
	state.Messages = []session.Message{{Role: "user", Content: "compacted summary"}}
	return "compacted summary", nil
}

type stubManager struct {
	sessions []session.Session
	current  *session.Session
	lines    []session.Line
}

func expandAllProcessFolds(m *Model) {
	lines := m.manager.CurrentLines()
	for _, seg := range splitConvSegments(lines) {
		if !seg.single && turnHasProcess(lines, seg.start, seg.end) {
			m.expandedProcess[seg.start] = true
		}
	}
	m.updateViewport()
}

func newStubManager() *stubManager {
	return &stubManager{
		current: &session.Session{ID: "test-session", Mode: "read", Model: "test-model"},
		lines:   []session.Line{},
	}
}

func (m *stubManager) LoadOrCreate(mode, model, workspace string) (*session.Session, error) {
	return m.current, nil
}
func (m *stubManager) NewSession(mode, model, workspace string) (*session.Session, error) {
	m.current = &session.Session{ID: "new-session", Mode: mode, Model: model}
	m.lines = []session.Line{}
	return m.current, nil
}
func (m *stubManager) SwitchSession(id string) (*session.Session, error) {
	return m.current, nil
}
func (m *stubManager) AppendLine(line session.Line) error {
	m.lines = append(m.lines, line)
	return nil
}
func (m *stubManager) ClearCurrent() error {
	m.lines = []session.Line{{Type: "clear", Content: "session cleared"}}
	return nil
}
func (m *stubManager) ListSessions() ([]session.Session, error) {
	return m.sessions, nil
}
func (m *stubManager) Current() *session.Session    { return m.current }
func (m *stubManager) CurrentLines() []session.Line { return m.lines }
func (m *stubManager) UpdateMode(mode string) error {
	m.current.Mode = mode
	return nil
}
func (m *stubManager) RenameCurrent(name string) error {
	m.current.Name = name
	return nil
}
func (m *stubManager) PersistCurrent() error { return nil }
func (m *stubManager) SetSubTrace(idx int, trace []session.Line) error {
	if idx < 0 || idx >= len(m.lines) {
		return fmt.Errorf("line index %d out of range (%d lines)", idx, len(m.lines))
	}
	m.lines[idx].SubTrace = trace
	return nil
}
func (m *stubManager) LastLines(n int) []session.Line {
	if n <= 0 || len(m.lines) <= n {
		return m.lines
	}
	return m.lines[len(m.lines)-n:]
}

type testApplier struct {
	path    string
	content string
}

func (t *testApplier) ApplyWrite(path string, content string) error {
	t.path = path
	t.content = content
	return nil
}
func (t *testApplier) SetMode(string) {}

type noopStore struct{}

func (noopStore) Save(*session.State) error { return nil }

func testConfig() *config.Config {
	cfg := config.Default()
	cfg.ProviderKeys = map[string]config.ProviderCredentials{
		"anthropic": {Type: "anthropic", APIKey: "test-key", BaseURL: "https://api.anthropic.com"},
		"openai":    {Type: "openai", BaseURL: "https://api.openai.com/v1"},
		"glm":       {Type: "openai", BaseURL: "https://open.bigmodel.cn/api/paas/v4"},
	}
	cfg.ProviderModels = map[string][]config.ModelInfo{
		"anthropic": {
			{ID: "claude-sonnet-4-6", DisplayName: "Claude Sonnet 4.6"},
			{ID: "claude-opus-4-7", DisplayName: "Claude Opus 4.7"},
			{ID: "claude-haiku-4-5", DisplayName: "Claude Haiku 4.5"},
		},
		"openai": {
			{ID: "gpt-4o", DisplayName: "GPT-4o"},
			{ID: "gpt-4-turbo", DisplayName: "GPT-4 Turbo"},
		},
		"glm": {
			{ID: "glm-5.3", DisplayName: "GLM-5.3"},
			{ID: "glm-5.3-flash", DisplayName: "GLM-5.3-Flash"},
		},
	}
	return &cfg
}

func TestSlashCompletionTabAppliesSuggestion(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	model.input.SetValue("/h")
	model.refreshCompletion()
	if !model.slashOpen {
		t.Fatal("expected slash completion to open")
	}
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyTab})
	next := updated.(Model)
	if got := next.input.Value(); got != "/help" {
		t.Fatalf("expected /help after tab completion, got %q", got)
	}
}

func TestSlashCompletionEscCloses(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	model.input.SetValue("/h")
	model.refreshCompletion()
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	next := updated.(Model)
	if next.slashOpen {
		t.Fatal("expected slash completion to close on esc")
	}
}

func TestSlashCompletionEnterExecutesNoArgCommand(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	model.input.SetValue("/m")
	model.refreshCompletion()
	if !model.slashOpen {
		t.Fatal("expected slash completion to open")
	}
	// Suggestions sort alphabetically: /mcp (0), /memories (1), /memory (2),
	// /mode (3), /model (4).
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyDown})
	next := updated.(Model)
	if next.slashIndex != 1 {
		t.Fatalf("expected slashIndex 1 after down arrow, got %d", next.slashIndex)
	}
	updated, _ = next.Update(tea.KeyMsg{Type: tea.KeyDown})
	next = updated.(Model)
	if next.slashIndex != 2 {
		t.Fatalf("expected slashIndex 2 after second down arrow, got %d", next.slashIndex)
	}
	updated, _ = next.Update(tea.KeyMsg{Type: tea.KeyDown})
	next = updated.(Model)
	if next.slashIndex != 3 {
		t.Fatalf("expected slashIndex 3 after third down arrow, got %d", next.slashIndex)
	}
	updated, _ = next.Update(tea.KeyMsg{Type: tea.KeyDown})
	next = updated.(Model)
	if next.slashIndex != 4 {
		t.Fatalf("expected slashIndex 4 after fourth down arrow, got %d", next.slashIndex)
	}
	// /model takes no arguments, so Enter enters the command directly instead
	// of only writing "/model" into the input box for a second Enter.
	updated, _ = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next = updated.(Model)
	if next.overlay != overlayModel {
		t.Fatalf("expected model overlay to open directly, got overlay %v", next.overlay)
	}
	if next.input.Value() != "" {
		t.Fatalf("expected input cleared after command ran, got %q", next.input.Value())
	}
	if next.slashOpen {
		t.Fatal("popup should close after executing command")
	}
}

func TestSlashCompletionEnterKeepsArgCommandInInput(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	model.input.SetValue("/mo")
	model.refreshCompletion()
	if !model.slashOpen || len(model.slashSuggestions) == 0 || model.slashSuggestions[0].Value != "/mode" {
		t.Fatalf("expected /mode suggestion first, got %+v", model.slashSuggestions)
	}
	// /mode accepts arguments, so Enter fills the input (with a trailing space)
	// and waits for the user to type or submit.
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next := updated.(Model)
	if next.overlay != overlayNone {
		t.Fatalf("arg command must not execute on first Enter, overlay=%v", next.overlay)
	}
	if got := next.input.Value(); got != "/mode " {
		t.Fatalf("input after Enter = %q, want /mode ", got)
	}
	if next.slashOpen {
		t.Fatal("popup should close after filling arg command")
	}
	// A second Enter runs the command with no argument.
	updated, _ = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next = updated.(Model)
	if next.overlay != overlayMode {
		t.Fatalf("expected mode overlay on second Enter, got %v", next.overlay)
	}
}

func TestSlashExactNoArgCommandExecutesOnFirstEnter(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	model.input.SetValue("/he")
	model.refreshCompletion()
	if !model.slashOpen || len(model.slashSuggestions) == 0 || model.slashSuggestions[0].Value != "/help" {
		t.Fatalf("expected /help suggestion, got %+v", model.slashSuggestions)
	}
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next := updated.(Model)
	lines := manager.CurrentLines()
	if len(lines) == 0 || lines[0].Type != "slash" || lines[0].Content != "/help" {
		t.Fatalf("expected /help executed on first Enter, got %+v", lines)
	}
	if next.input.Value() != "" || next.slashOpen {
		t.Fatalf("input/popup should be cleared after direct run: value=%q open=%v", next.input.Value(), next.slashOpen)
	}
}

func TestSessionCommandOpensSessionList(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	manager.sessions = []session.Session{
		{ID: "session-1", Mode: "read", UpdatedAt: state.UpdatedAt},
	}
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())

	// Simulate receiving sessions
	updated, _ := model.Update(sessionsLoadedMsg{sessions: manager.sessions})
	_ = updated

	// Enter /session command
	model.input.SetValue("/session")
	result := slash.Handle("/session", "read")
	if result.Action != slash.ActionShowSessions {
		t.Fatal("expected ActionShowSessions for /session")
	}
}

func TestSessionOverlayDefaultsToFirstHistory(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	manager.sessions = []session.Session{
		{ID: "session-1", Mode: "read", UpdatedAt: state.UpdatedAt},
		{ID: "session-2", Mode: "read", UpdatedAt: state.UpdatedAt},
	}
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	updated, _ := model.Update(sessionsLoadedMsg{sessions: manager.sessions})
	m := updated.(Model)

	m.input.SetValue("/session")
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.overlay != overlaySession {
		t.Fatalf("expected session overlay, got %v", m.overlay)
	}
	if m.sessionIndex != 1 {
		t.Fatalf("expected default selection on first history entry (index 1), got %d", m.sessionIndex)
	}

	// 空列表时回退到 "new session"（索引 0）
	empty := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	empty.input.SetValue("/session")
	updated, _ = empty.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.sessionIndex != 0 {
		t.Fatalf("expected default selection on new session (index 0) with empty list, got %d", m.sessionIndex)
	}
}

func TestSessionsLoadedAfterOpenDefaultsToFirstHistory(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())

	// 打开时列表还没加载（空），默认停在 "new"
	model.input.SetValue("/session")
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m := updated.(Model)
	if m.sessionIndex != 0 {
		t.Fatalf("expected index 0 before sessions load, got %d", m.sessionIndex)
	}

	// 加载完成后跳到第一条历史
	sessions := []session.Session{
		{ID: "session-1", Mode: "read", UpdatedAt: state.UpdatedAt},
		{ID: "session-2", Mode: "read", UpdatedAt: state.UpdatedAt},
	}
	updated, _ = m.Update(sessionsLoadedMsg{sessions: sessions})
	m = updated.(Model)
	if m.sessionIndex != 1 {
		t.Fatalf("expected index 1 after sessions load, got %d", m.sessionIndex)
	}
}

func TestRenderSessionListScrollWindow(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	model.height = 24 // 可见窗口 = (24-9)/2 = 7 条
	model.overlay = overlaySession

	sessions := make([]session.Session, 0, 20)
	for i := 0; i < 20; i++ {
		sessions = append(sessions, session.Session{
			ID:        fmt.Sprintf("session-%02d", i+1),
			Mode:      "read",
			UpdatedAt: state.UpdatedAt,
		})
	}
	updated, _ := model.Update(sessionsLoadedMsg{sessions: sessions})
	m := updated.(Model)

	// 选中第一条历史：窗口从头开始，末尾条目不渲染
	m.sessionIndex = 1
	out := m.renderSessionList()
	if !strings.Contains(out, "session-01") {
		t.Fatal("expected first session visible when selection at top")
	}
	if strings.Contains(out, "session-20") {
		t.Fatal("expected last session outside the scroll window")
	}

	// 选中最后一条：窗口滚到末尾，选中项可见且不再显示开头条目
	m.sessionIndex = 20
	out = m.renderSessionList()
	if !strings.Contains(out, "> session-20") {
		t.Fatal("expected selected last session visible in window")
	}
	if strings.Contains(out, "session-01") {
		t.Fatal("expected first session scrolled out of the window")
	}

	// 渲染行数有上界：标题 + new + 空行 + padding 2 行 + 窗口 7 条 × 2 行 = 19 行
	if got := strings.Count(strings.TrimRight(out, "\n"), "\n") + 1; got > 19 {
		t.Fatalf("expected rendered overlay to stay within 19 lines, got %d", got)
	}
}

func TestShiftTabChangesMode(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	_, _ = model.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if manager.current.Mode != "write" {
		t.Fatalf("expected mode to cycle to write, got %q", manager.current.Mode)
	}
}

func TestProviderCommandOpensOverlay(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	cfg := testConfig()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, cfg)

	// Simulate typing /provider and pressing Enter
	model.input.SetValue("/provider")
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next := updated.(Model)
	if next.overlay != overlayProvider {
		t.Fatalf("expected overlayProvider, got %v", next.overlay)
	}
	if next.configStep != 1 {
		t.Fatalf("expected configStep=1, got %d", next.configStep)
	}

	// Verify the overlay renders something (provider list)
	view := next.View()
	if !strings.Contains(view, "Select provider") {
		t.Fatalf("expected view to contain 'Select provider', got:\n%s", view)
	}
}

func TestRunLineModeAppliesPendingWrite(t *testing.T) {
	root := t.TempDir()
	state := session.NewState("write", "model", root)
	store := session.NewStore(root)
	manager := newStubManager()
	applier := &testApplier{}
	inputFile := filepath.Join(root, "input.txt")
	outputFile := filepath.Join(root, "output.txt")
	if err := os.WriteFile(inputFile, []byte("@write demo|updated\ny\n/exit\n"), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	in, err := os.Open(inputFile)
	if err != nil {
		t.Fatalf("open input: %v", err)
	}
	defer in.Close()
	out, err := os.Create(outputFile)
	if err != nil {
		t.Fatalf("create output: %v", err)
	}
	defer out.Close()

	if err := RunLineMode(context.Background(), stubRunner{}, manager, store, applier, state, testConfig(), in, out); err != nil {
		t.Fatalf("RunLineMode returned error: %v", err)
	}
	if applier.path == "" || applier.content != "updated\n" {
		t.Fatalf("expected pending write to be applied, got path=%q content=%q", applier.path, applier.content)
	}
}
func TestThinkingToggleEnterCollapsesAndExpands(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	if err := manager.AppendLine(session.Line{Type: "assistant", Content: "answer", Thinking: "step by step"}); err != nil {
		t.Fatalf("append line: %v", err)
	}
	model.updateViewport()

	// Default: process fold and thinking are both collapsed; only the answer shows.
	if content := model.renderLines(); strings.Contains(content, "step by step") || !strings.Contains(content, "执行过程") {
		t.Fatalf("default should fold thinking and show process header:\n%s", content)
	}
	// First Enter: open the overall process fold (thinking header still folded).
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next := updated.(Model)
	if !next.expandedProcess[0] {
		t.Fatalf("expected process fold expanded after first Enter, got %v", next.expandedProcess)
	}
	if next.expandedThinking[0] {
		t.Fatal("thinking should remain collapsed when process fold opens")
	}
	// Second Enter: expand the thinking block itself.
	updated, _ = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next = updated.(Model)
	if !next.expandedThinking[0] {
		t.Fatalf("expected thinking expanded after second Enter, got %v", next.expandedThinking)
	}
	if !strings.Contains(next.renderLines(), "step by step") {
		t.Fatal("expanded thinking content must be visible")
	}
}

func TestTurnFoldsIntermediateProcessAndKeepsFinalOutside(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	_ = manager.AppendLine(session.Line{Type: "user", Content: "fix bug"})
	_ = manager.AppendLine(session.Line{Type: "assistant", Content: "let me inspect", Thinking: "plan", Duration: "1s"})
	_ = manager.AppendLine(session.Line{Type: "tool", ToolName: "read_file", ToolInput: `{"path":"a.go"}`, ToolOutput: "line1\nline2", Duration: "0s"})
	_ = manager.AppendLine(session.Line{Type: "assistant", Content: "fixed it", Thinking: "verify"})
	model.updateViewport()

	// Default: one collapsed process fold hides intermediate output, tool card
	// and thinking; the final answer stays outside at top level.
	content := model.renderLines()
	if !strings.Contains(content, "▸ 执行过程 · 思考 2 · 输出 1 · 工具 1") {
		t.Fatalf("missing collapsed process summary:\n%s", content)
	}
	if !strings.Contains(content, "fixed") {
		t.Fatalf("final answer must stay outside the fold:\n%s", content)
	}
	for _, hidden := range []string{"inspect", "plan", "verify", "a.go"} {
		if strings.Contains(content, hidden) {
			t.Fatalf("collapsed fold leaked %q:\n%s", hidden, content)
		}
	}

	// Expanding the overall fold reveals intermediate narration, the tool card
	// and nested thinking headers (thinking still collapsed by default).
	model.expandedProcess[0] = true
	model.updateViewport()
	content = model.renderLines()
	if !strings.Contains(content, "▾ 执行过程") {
		t.Fatalf("expanded process header missing:\n%s", content)
	}
	if !strings.Contains(content, "inspect") || !strings.Contains(content, "a.go") {
		t.Fatalf("expanded fold missing intermediate output/tool:\n%s", content)
	}
	if strings.Contains(content, "plan") || strings.Contains(content, "verify") {
		t.Fatalf("nested thinking must remain collapsed:\n%s", content)
	}
	if got := strings.Count(content, "▸ 思考"); got != 2 {
		t.Fatalf("want 2 collapsed thinking headers, got %d:\n%s", got, content)
	}
	if strings.Index(content, "inspect") >= strings.Index(content, "fixed") {
		t.Fatalf("final answer must render after process content:\n%s", content)
	}
}

func TestStreamingAnswerStaysOutsideProcessFold(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	_ = manager.AppendLine(session.Line{Type: "user", Content: "go"})
	model.busy = true
	updated, _ := model.Update(outputMsg("\x00thinking:work"))
	model = updated.(Model)
	updated, _ = model.Update(outputMsg("final answer"))
	model = updated.(Model)
	model.typewriterPos = len(model.currentResponse)

	content := model.renderLines()
	if strings.Contains(content, "work") {
		t.Fatalf("streaming thinking must stay collapsed:\n%s", content)
	}
	if !strings.Contains(content, "执行过程") || !strings.Contains(content, "运行中") {
		t.Fatalf("running process header missing:\n%s", content)
	}
	if !strings.Contains(content, "final") || !strings.Contains(content, "answer") {
		t.Fatalf("streaming answer must render outside the fold:\n%s", content)
	}

	// Once the turn finishes, the process fold collapses by default and the
	// final answer remains the visible conclusion.
	updated, _ = model.Update(doneMsg{})
	model = updated.(Model)
	content = model.renderLines()
	if strings.Contains(content, "work") {
		t.Fatalf("finished thinking must stay collapsed:\n%s", content)
	}
	if !strings.Contains(content, "▸ 执行过程 · 思考 1") || !strings.Contains(content, "final") {
		t.Fatalf("finished turn should show collapsed fold + final answer:\n%s", content)
	}
}

func TestProcessFoldOnlyExpandedWhileRunning(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	_ = manager.AppendLine(session.Line{Type: "user", Content: "go"})
	_ = manager.AppendLine(session.Line{Type: "tool", ToolName: "read_file", ToolInput: `{"path":"a.go"}`, ToolOutput: "x", Duration: "0s"})

	// Idle / finished turns stay folded even without a final answer line.
	model.updateViewport()
	if content := model.renderLines(); !strings.Contains(content, "▸ 执行过程") || strings.Contains(content, "a.go") {
		t.Fatalf("idle turn should keep process folded:\n%s", content)
	}

	// While the turn is executing, the process fold is expanded by default.
	model.busy = true
	model.updateViewport()
	if content := model.renderLines(); !strings.Contains(content, "执行过程") || !strings.Contains(content, "运行中") || !strings.Contains(content, "a.go") {
		t.Fatalf("running turn should expand process:\n%s", content)
	}

	// Manual toggles during a run are discarded when the turn finishes.
	model.expandedProcess[0] = true
	updated, _ := model.Update(doneMsg{})
	next := updated.(Model)
	if _, ok := next.expandedProcess[0]; ok {
		t.Fatalf("finish should clear runtime process override, got %v", next.expandedProcess)
	}
	if content := next.renderLines(); !strings.Contains(content, "▸ 执行过程") || strings.Contains(content, "a.go") {
		t.Fatalf("finished turn must collapse process:\n%s", content)
	}
}

func TestUserMessageBackgroundFitsViewport(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	model.viewport.Width = 40
	_ = manager.AppendLine(session.Line{Type: "user", Content: "hello\n这是一条比较长的用户消息，用来确认带底色的消息块在狭窄视口里也会正常换行而不会溢出。"})
	for _, row := range strings.Split(model.renderLines(), "\n") {
		if w := lipgloss.Width(row); w > model.viewport.Width {
			t.Fatalf("user message row width %d exceeds viewport %d:\n%s", w, model.viewport.Width, row)
		}
	}
}

func TestThinkingMouseClickToggles(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	if err := manager.AppendLine(session.Line{Type: "assistant", Content: "answer", Thinking: "step by step"}); err != nil {
		t.Fatalf("append line: %v", err)
	}
	model.updateViewport()

	findRow := func(content, substr string, exclude string) int {
		for i, l := range strings.Split(content, "\n") {
			if strings.Contains(l, substr) && (exclude == "" || !strings.Contains(l, exclude)) {
				return i
			}
		}
		return -1
	}
	clickRow := func(m Model, contentRow int) Model {
		y := contentRow - m.viewport.YOffset + 1
		updated, _ := m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 2, Y: y})
		return updated.(Model)
	}

	// Click the overall process header to expand the fold.
	content := model.renderLines()
	foldRow := findRow(content, "执行过程", "")
	if foldRow < 0 {
		t.Fatalf("no process fold found:\n%s", content)
	}
	next := clickRow(model, foldRow)
	if !next.expandedProcess[0] {
		t.Fatalf("click on process header must expand fold, got %v", next.expandedProcess)
	}
	if next.expandedThinking[0] {
		t.Fatal("thinking must remain collapsed after expanding process")
	}
	content = next.renderLines()
	if strings.Contains(content, "step by step") {
		t.Fatal("collapsed thinking content must be hidden")
	}
	thinkRow := findRow(content, "思考", "执行过程")
	if thinkRow < 0 {
		t.Fatalf("no thinking toggle found:\n%s", content)
	}
	// Click the thinking header: expand it.
	next = clickRow(next, thinkRow)
	if !next.expandedThinking[0] {
		t.Fatalf("expected thinking expanded after click, got %v", next.expandedThinking)
	}
	if !strings.Contains(next.renderLines(), "step by step") {
		t.Fatal("expanded thinking content must be visible")
	}
	// Click again to collapse it.
	content = next.renderLines()
	thinkRow = findRow(content, "▾ 思考", "")
	next = clickRow(next, thinkRow)
	if next.expandedThinking[0] {
		t.Fatalf("expected thinking collapsed after second click, got %v", next.expandedThinking)
	}
}

func TestThinkingMouseClickDuringStreaming(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	// Simulate an in-flight response with streaming thinking
	model.busy = true
	model.currentResponse = "answer"
	model.thinkingContent = "step by step"
	model.updateViewport()

	content := model.renderLines()
	thinkRow := -1
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "思考") && !strings.Contains(l, "执行过程") {
			thinkRow = i
			break
		}
	}
	if thinkRow < 0 {
		t.Fatalf("no streaming thinking toggle found in rendered content:\n%s", content)
	}
	if model.expandedThinking[-1] {
		t.Fatal("streaming thinking must be collapsed by default")
	}
	y := thinkRow - model.viewport.YOffset + 1

	updated, _ := model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 2, Y: y})
	next := updated.(Model)
	if !next.expandedThinking[-1] {
		t.Fatalf("expected streaming thinking expanded after click, got %v", next.expandedThinking[-1])
	}
}

func TestMouseClickOutsideViewportIgnored(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	if err := manager.AppendLine(session.Line{Type: "assistant", Content: "answer", Thinking: "step by step"}); err != nil {
		t.Fatalf("append line: %v", err)
	}
	model.updateViewport()

	// Click on the status bar (row 0): must not toggle
	updated, _ := model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 2, Y: 0})
	next := updated.(Model)
	if next.expandedProcess[0] || next.expandedThinking[0] {
		t.Fatal("click on status bar must not toggle")
	}
	// Click on a non-toggle content row below the process header: must not toggle
	y := 2 // viewport content line 1 (blank line between fold header and answer)
	updated, _ = model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 2, Y: y})
	next = updated.(Model)
	if next.expandedProcess[0] || next.expandedThinking[0] {
		t.Fatal("click on a non-toggle row must not toggle")
	}
	// Release (not a press) must not toggle either
	updated, _ = model.Update(tea.MouseMsg{Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft, X: 2, Y: y + 1})
	next = updated.(Model)
	if next.expandedProcess[0] || next.expandedThinking[0] {
		t.Fatal("mouse release must not toggle")
	}
}

// TestThinkingStreamsCollapsedByDefault verifies thinking stays folded while
// streaming, with its presence visible through the process header and the
// nested "▸ 思考" toggle; expanding via Enter reveals the streamed text.
func TestThinkingStreamsCollapsedByDefault(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	model.busy = true

	updated, _ := model.Update(outputMsg("\x00thinking:step by step "))
	updated, _ = updated.Update(outputMsg("\x00thinking:carefully"))
	next := updated.(Model)
	if next.expandedThinking[-1] {
		t.Fatal("streaming thinking must be collapsed by default")
	}
	content := next.renderLines()
	if strings.Contains(content, "step by step") {
		t.Fatalf("collapsed streaming thinking content must be hidden:\n%s", content)
	}
	if !strings.Contains(content, "执行过程") || !strings.Contains(content, "▸ 思考") {
		t.Fatalf("process and collapsed thinking headers must render:\n%s", content)
	}
	// Expand streaming thinking with Enter (empty input while busy).
	updated, _ = next.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next = updated.(Model)
	if !next.expandedThinking[-1] {
		t.Fatal("Enter should expand streaming thinking")
	}
	// Let the render tick reveal the buffered thinking text.
	for i := 0; i < 50 && next.thinkingTypewriterPos < len(next.thinkingContent); i++ {
		updated, _ = next.Update(renderTickMsg(time.Now()))
		next = updated.(Model)
	}
	content = next.renderLines()
	if !strings.Contains(content, "step by step carefully") {
		t.Fatalf("expanded thinking content must be visible while streaming:\n%s", content)
	}
	if !strings.Contains(content, "思考 · 持续了") {
		t.Fatalf("expanded thinking header must render:\n%s", content)
	}
}

// TestAnswerKeepsThinkingCollapsed verifies thinking stays folded once answer
// text starts streaming, while the answer itself renders outside the fold.
func TestAnswerKeepsThinkingCollapsed(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	model.busy = true
	updated, _ := model.Update(outputMsg("\x00thinking:step by step"))
	updated, _ = updated.Update(outputMsg("hello "))
	updated, _ = updated.Update(outputMsg("world"))
	next := updated.(Model)
	// Advance the typewriter so the buffered text becomes visible.
	for i := 0; i < 50 && next.typewriterPos < len(next.currentResponse); i++ {
		updated, _ = next.Update(renderTickMsg(time.Now()))
		next = updated.(Model)
	}
	if next.expandedThinking[-1] {
		t.Fatal("thinking must stay collapsed once the answer starts")
	}
	content := next.renderLines()
	// ANSI markup wraps words separately, so match single tokens.
	if !strings.Contains(content, "hello") || !strings.Contains(content, "world") {
		t.Fatalf("answer must render outside the fold:\n%s", content)
	}
	if strings.Contains(content, "step by step") {
		t.Fatalf("collapsed thinking content must stay hidden:\n%s", content)
	}
	if !strings.Contains(content, "执行过程") || !strings.Contains(content, "▸ 思考") {
		t.Fatalf("fold and thinking headers must render:\n%s", content)
	}
}

// TestManualExpandSurvivesAnswerStart verifies a user-initiated expansion
// isn't undone when the answer starts streaming.
func TestManualExpandSurvivesAnswerStart(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	model.busy = true
	updated, _ := model.Update(outputMsg("\x00thinking:step by step"))
	// User expands the thinking block manually while streaming (Enter with empty input).
	updated, _ = updated.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next := updated.(Model)
	if !next.expandedThinking[-1] {
		t.Fatal("manual Enter toggle should expand streaming thinking")
	}
	// Answer starts: the block must stay expanded.
	updated, _ = next.Update(outputMsg("the answer"))
	final := updated.(Model)
	if !final.expandedThinking[-1] {
		t.Fatal("manual expansion must survive answer start")
	}
	for i := 0; i < 50 && final.thinkingTypewriterPos < len(final.thinkingContent); i++ {
		updated, _ = final.Update(renderTickMsg(time.Now()))
		final = updated.(Model)
	}
	if !strings.Contains(final.renderLines(), "step by step") {
		t.Fatal("expanded thinking content must stay visible")
	}
}

// TestClickToggleWithWideLineAbove is the regression test for click mapping:
// the viewport soft-wraps content lines wider than its width into multiple
// rows, so toggle rows must be counted with wrapping, not raw newlines.
func TestClickToggleWithWideLineAbove(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	wide := strings.Repeat("很宽的一行", 40) // ~320 display cells > viewport width 80
	if err := manager.AppendLine(session.Line{Type: "user", Content: wide}); err != nil {
		t.Fatalf("append line: %v", err)
	}
	if err := manager.AppendLine(session.Line{Type: "assistant", Content: "answer", Thinking: "step by step"}); err != nil {
		t.Fatalf("append line: %v", err)
	}
	model.updateViewport()

	// Reproduce the viewport's own wrapping to find the row the toggle lands on.
	content := model.renderLines()
	vw := model.viewport.Width
	wrapped := lipgloss.NewStyle().Width(vw).MaxWidth(vw).Render(content)
	toggleRow := -1
	for i, l := range strings.Split(wrapped, "\n") {
		if strings.Contains(l, "执行过程") {
			toggleRow = i
			break
		}
	}
	if toggleRow < 0 {
		t.Fatalf("no process fold toggle found:\n%s", wrapped)
	}
	y := toggleRow - model.viewport.YOffset + 1
	updated, _ := model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 2, Y: y})
	next := updated.(Model)
	if !next.expandedProcess[0] {
		t.Fatalf("click must toggle process fold even with a wide line above (toggle row %d)", toggleRow)
	}
}

// TestRenderTickRevealsTypewriter verifies the render tick keeps rescheduling
// while busy and progressively reveals both the answer and thinking text.
func TestRenderTickRevealsTypewriter(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	model.busy = true
	answer := strings.Repeat("answer ", 80)
	updated, _ := model.Update(outputMsg("\x00thinking:thought "))
	updated, _ = updated.Update(outputMsg(answer))
	m := updated.(Model)
	if m.typewriterPos >= len(answer) {
		t.Fatal("typewriter must start behind the buffered text")
	}
	for i := 0; i < 100 && (m.typewriterPos < len(answer) || m.thinkingTypewriterPos < len("thought ")); i++ {
		updated, cmd := m.Update(renderTickMsg(time.Now()))
		if cmd == nil {
			t.Fatal("render tick must reschedule itself while busy")
		}
		m = updated.(Model)
	}
	if m.typewriterPos != len(answer) || m.thinkingTypewriterPos != len("thought ") {
		t.Fatalf("typewriter must catch up: text %d/%d thinking %d/%d",
			m.typewriterPos, len(answer), m.thinkingTypewriterPos, len("thought "))
	}
	// Once idle the tick stops rescheduling.
	m.busy = false
	_, cmd := m.Update(renderTickMsg(time.Now()))
	if cmd != nil {
		t.Fatal("render tick must stop when not busy")
	}
}

// TestToolCallResetsStreamingState verifies the streaming state is cleared
// after a tool call, so the next segment types out from scratch instead of
// inheriting the previous typewriter offset.
func TestToolCallResetsStreamingState(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	model.busy = true
	updated, _ := model.Update(outputMsg("\x00thinking:plan it"))
	updated, _ = updated.Update(outputMsg("let me check"))
	// Advance the tick once so the typewriter offsets move off zero.
	updated, _ = updated.Update(renderTickMsg(time.Now()))
	m := updated.(Model)
	if m.typewriterPos == 0 || m.thinkingTypewriterPos == 0 {
		t.Fatalf("precondition: tick should advance typewriter offsets, got text=%d thinking=%d", m.typewriterPos, m.thinkingTypewriterPos)
	}
	updated, _ = m.Update(toolMsg{call: agent.ToolCall{Name: "read_file", Output: "data"}})
	next := updated.(Model)
	if next.typewriterPos != 0 || next.thinkingTypewriterPos != 0 {
		t.Fatalf("streaming state must reset after a tool call, got text=%d thinking=%d", next.typewriterPos, next.thinkingTypewriterPos)
	}
	if next.thinkingContent != "" || next.currentResponse != "" {
		t.Fatalf("streaming buffers must be flushed into history, got %q / %q", next.thinkingContent, next.currentResponse)
	}
	if next.expandedThinking[-1] {
		t.Fatal("streaming thinking state must be cleared after a tool call")
	}
}

// TestInterruptFinalizesPartialResponse verifies Esc persists whatever already
// streamed instead of leaving a frozen partial streaming block.
func TestInterruptFinalizesPartialResponse(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	model.busy = true
	model.cancel = func() {}
	updated, _ := model.Update(outputMsg("partial answer"))
	updated, _ = updated.Update(tea.KeyMsg{Type: tea.KeyEsc})
	next := updated.(Model)
	if next.currentResponse != "" {
		t.Fatalf("streaming buffer must be finalized on interrupt, got %q", next.currentResponse)
	}
	found := false
	for _, l := range manager.lines {
		if l.Type == "assistant" && l.Content == "partial answer" {
			found = true
		}
	}
	if !found {
		t.Fatalf("partial answer must be persisted to history, lines=%+v", manager.lines)
	}
}

// TestThinkingRendersAboveAnswer verifies thinking renders above (before) the
// assistant answer once its process fold is opened, matching production order.
func TestThinkingRendersAboveAnswer(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	if err := model.manager.(*stubManager).AppendLine(session.Line{Type: "assistant", Content: "the answer", Thinking: "the thinking"}); err != nil {
		t.Fatalf("append line: %v", err)
	}
	if content := func() string { model.updateViewport(); return model.renderLines() }(); strings.Contains(content, "the thinking") {
		t.Fatalf("thinking must be collapsed by default:\n%s", content)
	}
	model.expandedProcess[0] = true
	model.expandedThinking[0] = true
	model.updateViewport()

	toggleIdx := -1
	bodyIdx := -1
	answerIdx := -1
	for i, l := range strings.Split(model.renderLines(), "\n") {
		if strings.Contains(l, "思考") && !strings.Contains(l, "执行过程") && toggleIdx < 0 {
			toggleIdx = i
		}
		if strings.Contains(l, "the thinking") && bodyIdx < 0 {
			bodyIdx = i
		}
		// ANSI escape sequences render words separately; match a plain token.
		if strings.Contains(l, "answer") && answerIdx < 0 {
			answerIdx = i
		}
	}
	if toggleIdx < 0 || answerIdx < 0 || bodyIdx < 0 {
		t.Fatalf("missing thinking/answer:\n%s", model.renderLines())
	}
	if toggleIdx >= answerIdx || bodyIdx >= answerIdx {
		t.Fatalf("thinking (header %d, body %d) must appear above answer (line %d):\n%s", toggleIdx, bodyIdx, answerIdx, model.renderLines())
	}
}

// TestThinkingCollapseWithMultilineExpansion guards against a line-number
// shift: when a thinking block above is expanded to multiple lines, clicking a
// later toggle must still resolve to that toggle's own line (not one offset by
// the expanded rows). This is the collapse bug the cumulative line counter fixes.
func TestThinkingCollapseWithMultilineExpansion(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	// Two consecutive standalone assistant replies form separate turns; open the
	// first turn's thinking to expand multiple rows above the second toggle.
	multi := "line1\nline2\nline3"
	_ = manager.AppendLine(session.Line{Type: "assistant", Content: "answer one", Thinking: multi})
	_ = manager.AppendLine(session.Line{Type: "assistant", Content: "answer two", Thinking: multi})
	model.expandedProcess[0] = true
	model.expandedProcess[1] = true
	model.expandedThinking[0] = true
	model.updateViewport()

	content := model.renderLines()

	// Locate the SECOND thinking toggle in the rendered content and click it.
	lines := strings.Split(content, "\n")
	secondToggle := -1
	count := 0
	for i, l := range lines {
		if strings.Contains(l, "思考") && !strings.Contains(l, "执行过程") {
			count++
			if count == 2 {
				secondToggle = i
				break
			}
		}
	}
	if secondToggle < 0 {
		t.Fatalf("no second thinking toggle found:\n%s", content)
	}
	y := secondToggle - model.viewport.YOffset + 1
	updated, _ := model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 2, Y: y})
	next := updated.(Model)
	if !next.expandedThinking[1] {
		t.Fatalf("click on second toggle (content line %d) must expand thinking #2, got expandedThinking=%v", secondToggle, next.expandedThinking)
	}
	// First block must remain expanded.
	if !next.expandedThinking[0] {
		t.Fatalf("first thinking block should stay expanded, got %v", next.expandedThinking)
	}
}

func TestModelSelectLabel(t *testing.T) {
	info := config.ModelInfo{ID: "claude-sonnet-5", DisplayName: "Claude Sonnet 5", Thinking: true, Vision: true}
	if got := modelSelectLabel(info); got != "Claude Sonnet 5 (claude-sonnet-5) [thinking, vision]" {
		t.Fatalf("unexpected label: %q", got)
	}
	// Missing display name falls back to the ID; no caps means no bracket suffix.
	if got := modelSelectLabel(config.ModelInfo{ID: "gpt-x"}); got != "gpt-x (gpt-x)" {
		t.Fatalf("unexpected label: %q", got)
	}
}

func TestAgentCommandOpensOverlay(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())

	model.input.SetValue("/agent")
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next := updated.(Model)
	if next.overlay != overlayAgent {
		t.Fatalf("expected overlayAgent, got %v", next.overlay)
	}
	view := next.View()
	if !strings.Contains(view, "Agent（↑↓ 选择") {
		t.Fatalf("expected view to contain agent picker header, got:\n%s", view)
	}
	if !strings.Contains(view, "default") {
		t.Fatalf("expected default agent in view, got:\n%s", view)
	}
}

func TestAgentOverlayEnterSwitchesPersona(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	cfg := testConfig()
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, cfg)

	// Open the overlay and move to "reviewer" (index 2 in defaultAgents)
	model.OpenOverlay("agent")
	for i := 0; i < 2; i++ {
		updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyDown})
		model = updated.(Model)
	}
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next := updated.(Model)
	if next.overlay != overlayNone {
		t.Fatalf("expected overlay closed after Enter, got %v", next.overlay)
	}
	if cfg.Agent.Name != "reviewer" {
		t.Fatalf("expected cfg agent switched to reviewer, got %q", cfg.Agent.Name)
	}
	// The switch is announced and the status bar shows the active persona
	found := false
	for _, line := range next.manager.CurrentLines() {
		if line.Type == "system" && strings.Contains(line.Content, "reviewer") {
			found = true
		}
	}
	if !found {
		t.Fatal("expected a system line announcing the agent switch")
	}
	if !strings.Contains(next.status, "agent=reviewer") {
		t.Fatalf("expected status to show agent=reviewer, got %q", next.status)
	}
}
