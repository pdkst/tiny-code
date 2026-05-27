package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"tiny-code/internal/agent"
	"tiny-code/internal/config"
	"tiny-code/internal/session"
	"tiny-code/internal/slash"
	"tiny-code/internal/tools"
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

type stubManager struct {
	sessions  []session.Session
	current   *session.Session
	lines     []session.Line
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
func (m *stubManager) Current() *session.Session { return m.current }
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
	cfg.ProviderModels = map[string][]string{
		"anthropic": {"claude-sonnet-4-6", "claude-opus-4-7", "claude-haiku-4-5"},
		"openai":    {"gpt-4o", "gpt-4-turbo"},
		"glm":       {"glm-4-plus", "glm-4-flash", "glm-4-long"},
	}
	return &cfg
}

func TestSlashCompletionTabAppliesSuggestion(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	model.input.SetValue("/h")
	model.refreshSlashCompletion()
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
	model.refreshSlashCompletion()
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	next := updated.(Model)
	if next.slashOpen {
		t.Fatal("expected slash completion to close on esc")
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