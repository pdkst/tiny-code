package slash

import (
	"fmt"
	"testing"
)

func TestHandleModeSwitch(t *testing.T) {
	result := Handle("/mode write", "read")
	if !result.Handled {
		t.Fatal("expected slash command to be handled")
	}
	if result.Output != "mode: write" {
		t.Fatalf("expected 'mode: write', got %q", result.Output)
	}
	if result.Data != "write" {
		t.Fatalf("expected Data='write', got %q", result.Data)
	}
}

func TestHandleModeShow(t *testing.T) {
	result := Handle("/mode", "read")
	if !result.Handled {
		t.Fatal("expected /mode to be handled")
	}
	if result.Action != ActionShowModes {
		t.Fatalf("expected ActionShowModes, got %v", result.Action)
	}
}

func TestHandleSessionCommands(t *testing.T) {
	for _, cmd := range []string{"/session", "/history", "/resume"} {
		result := Handle(cmd, "read")
		if !result.Handled {
			t.Fatalf("expected %s to be handled", cmd)
		}
		if result.Action != ActionShowSessions {
			t.Fatalf("expected ActionShowSessions for %s, got %v", cmd, result.Action)
		}
	}
}

func TestHandleClear(t *testing.T) {
	result := Handle("/clear", "read")
	if !result.Handled {
		t.Fatal("expected /clear to be handled")
	}
	if result.Output != "session cleared" {
		t.Fatalf("expected 'session cleared', got %q", result.Output)
	}
}

func TestHandleNew(t *testing.T) {
	result := Handle("/new", "read")
	if !result.Handled {
		t.Fatal("expected /new to be handled")
	}
	if result.Output != "new session created" {
		t.Fatalf("expected 'new session created', got %q", result.Output)
	}
}

func TestHandleModel(t *testing.T) {
	result := Handle("/model", "read")
	if !result.Handled {
		t.Fatal("expected /model to be handled")
	}
	if result.Action != ActionShowModelList {
		t.Fatalf("expected ActionShowModelList, got %v", result.Action)
	}
}

func TestHandleProvider(t *testing.T) {
	result := Handle("/provider", "read")
	if !result.Handled {
		t.Fatal("expected /provider to be handled")
	}
	if result.Action != ActionShowProviders {
		t.Fatalf("expected ActionShowProviders, got %v", result.Action)
	}
}

func TestHandleExit(t *testing.T) {
	result := Handle("/exit", "read")
	if !result.Handled {
		t.Fatal("expected /exit to be handled")
	}
	if !result.Exit {
		t.Fatal("expected Exit=true")
	}
}

func TestHandleRename(t *testing.T) {
	result := Handle("/rename my-session", "read")
	if !result.Handled {
		t.Fatal("expected /rename to be handled")
	}
	if result.Data != "my-session" {
		t.Fatalf("expected Data='my-session', got %q", result.Data)
	}
}

func TestHandleUnknownCommand(t *testing.T) {
	result := Handle("/unknown", "read")
	if !result.Handled {
		t.Fatal("expected unknown command to be handled")
	}
	if result.Output != "unknown command: /unknown" {
		t.Fatalf("expected 'unknown command: /unknown', got %q", result.Output)
	}
}

func TestCompleteCommands(t *testing.T) {
	suggestions := Complete("/h")
	if len(suggestions) < 2 {
		t.Fatalf("expected at least 2 suggestions, got %d", len(suggestions))
	}
}

func TestCompleteSortedAlphabetically(t *testing.T) {
	suggestions := Complete("/")
	for i := 1; i < len(suggestions); i++ {
		if suggestions[i-1].Value > suggestions[i].Value {
			t.Fatalf("suggestions not sorted: %s > %s at index %d", suggestions[i-1].Value, suggestions[i].Value, i)
		}
	}
}

func TestCompleteCommandsPrefix(t *testing.T) {
	suggestions := Complete("/he")
	if len(suggestions) != 1 {
		t.Fatalf("expected 1 suggestion for /he, got %d", len(suggestions))
	}
	if suggestions[0].Value != "/help" {
		t.Fatalf("expected /help suggestion, got %q", suggestions[0].Value)
	}
}

func TestCompleteModeValues(t *testing.T) {
	suggestions := Complete("/mode w")
	if len(suggestions) != 1 {
		t.Fatalf("expected 1 suggestion, got %d", len(suggestions))
	}
	if suggestions[0].Value != "write" {
		t.Fatalf("expected write suggestion, got %q", suggestions[0].Value)
	}
}

func TestApplySuggestion(t *testing.T) {
	if got := ApplySuggestion("/mo", Suggestion{Value: "/mode"}); got != "/mode " {
		t.Fatalf("expected /mode with trailing space, got %q", got)
	}
	if got := ApplySuggestion("/mode w", Suggestion{Value: "write"}); got != "/mode write" {
		t.Fatalf("expected /mode write, got %q", got)
	}
	// Optional-arg commands also get a trailing space so the argument can be
	// typed directly after selecting the command.
	if got := ApplySuggestion("/models", Suggestion{Value: "/models"}); got != "/models " {
		t.Fatalf("expected /models with trailing space, got %q", got)
	}
}

func TestTakesArgs(t *testing.T) {
	cases := map[string]bool{
		"/help":     false,
		"/h":        false,
		"/clear":    false,
		"/exit":     false,
		"/model":    false,
		"/session":  false,
		"/status":   false,
		"/mode":     true,
		"/models":   true,
		"/agent":    true,
		"/rename":   true,
		"/export":   true,
		"/skill":    true,
		"/memory":   true,
		"/memories": true,
		"/mcp":      true,
	}
	for name, want := range cases {
		if got := TakesArgs(name); got != want {
			t.Errorf("TakesArgs(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestCommandsList(t *testing.T) {
	defs := Commands()
	if len(defs) < 8 {
		t.Fatalf("expected at least 8 command definitions, got %d", len(defs))
	}
}

type fakeEffectContext struct {
	setAgent string
	setErr   error
	lastMode string
}

func (f *fakeEffectContext) Mode() string                            { return "read" }
func (f *fakeEffectContext) SetMode(mode string)                     { f.lastMode = mode }
func (f *fakeEffectContext) Model() string                           { return "test-model" }
func (f *fakeEffectContext) Workspace() string                       { return "." }
func (f *fakeEffectContext) NewSession(string, string, string) error { return nil }
func (f *fakeEffectContext) ClearSession() error                     { return nil }
func (f *fakeEffectContext) RenameSession(string) error              { return nil }
func (f *fakeEffectContext) ListSessions() ([]SessionInfo, error)    { return nil, nil }
func (f *fakeEffectContext) SwitchSession(string) error              { return nil }
func (f *fakeEffectContext) SetAgent(name string) error {
	f.setAgent = name
	return f.setErr
}
func (f *fakeEffectContext) OpenOverlay(string)    {}
func (f *fakeEffectContext) CloseOverlay()         {}
func (f *fakeEffectContext) SetInput(string)       {}
func (f *fakeEffectContext) AppendLine(LineInfo)   {}
func (f *fakeEffectContext) RefreshView()          {}
func (f *fakeEffectContext) UpdateStatus()         {}
func (f *fakeEffectContext) CloseSlashCompletion() {}

func TestHandleAgentShow(t *testing.T) {
	result := Handle("/agent", "read")
	if !result.Handled {
		t.Fatal("expected /agent to be handled")
	}
	if result.Action != ActionShowAgents {
		t.Fatalf("expected ActionShowAgents, got %v", result.Action)
	}
}

func TestHandleAgentSwitchRunsEffect(t *testing.T) {
	result := Handle("/agent reviewer", "read")
	if !result.Handled {
		t.Fatal("expected /agent reviewer to be handled")
	}
	if result.Effect == nil {
		t.Fatal("expected switch effect")
	}
	ctx := &fakeEffectContext{}
	applied := result.Effect(ctx)
	if ctx.setAgent != "reviewer" {
		t.Fatalf("expected SetAgent(reviewer), got %q", ctx.setAgent)
	}
	if applied.Output != "agent switched to reviewer" {
		t.Fatalf("unexpected output: %q", applied.Output)
	}

	// Unknown agent reports an error instead of switching
	result = Handle("/agent nope", "read")
	ctx = &fakeEffectContext{setErr: fmt.Errorf("unknown agent: nope")}
	applied = result.Effect(ctx)
	if applied.Output != "agent: unknown agent: nope" {
		t.Fatalf("expected unknown agent output, got %q", applied.Output)
	}
}
