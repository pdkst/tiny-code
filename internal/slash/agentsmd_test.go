package slash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandleInitSubmitsPrompt(t *testing.T) {
	result := Handle("/init", "read")
	if !result.Handled {
		t.Fatal("expected /init to be handled")
	}
	if result.Action != ActionSubmitPrompt {
		t.Fatalf("expected ActionSubmitPrompt, got %v", result.Action)
	}
	if !strings.Contains(result.Data, "AGENTS.md") {
		t.Fatalf("init prompt should mention AGENTS.md, got %q", result.Data)
	}
	if result.Effect == nil {
		t.Fatal("expected a mode-warning effect")
	}
}

func TestInitEffectWarnsInReadOnlyModes(t *testing.T) {
	for _, mode := range []string{"read", "plan"} {
		cmd := &InitCommand{}
		result := cmd.Handle("/init")
		eff := result.Effect
		if eff == nil {
			t.Fatalf("no effect for mode %s", mode)
		}
		out := eff(stubEffectContext{mode: mode}).Output
		if !strings.Contains(out, mode) || !strings.Contains(out, "/mode write") {
			t.Fatalf("effect output for %s = %q, want a write-mode hint", mode, out)
		}
	}
	cmd := &InitCommand{}
	out := cmd.Handle("/init").Effect(stubEffectContext{mode: "write"}).Output
	if out != "" {
		t.Fatalf("write mode should not warn, got %q", out)
	}
}

func TestHandleCompact(t *testing.T) {
	result := Handle("/compact", "read")
	if !result.Handled {
		t.Fatal("expected /compact to be handled")
	}
	if result.Action != ActionCompact {
		t.Fatalf("expected ActionCompact, got %v", result.Action)
	}
}

func TestMemoryShowsStatus(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	SetWorkspaceProvider(func() string { return root })

	result := Handle("/memory", "read")
	if !result.Handled {
		t.Fatal("expected /memory to be handled")
	}
	if !strings.Contains(result.Output, "not found (project)") {
		t.Fatalf("/memory output = %q, want missing-file report", result.Output)
	}

	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("be terse"), 0o644); err != nil {
		t.Fatal(err)
	}
	result = Handle("/memory", "read")
	if !strings.Contains(result.Output, "be terse") {
		t.Fatalf("/memory output = %q, want file content", result.Output)
	}
}

func TestMemoryOpenReturnsProjectPath(t *testing.T) {
	root := t.TempDir()
	SetWorkspaceProvider(func() string { return root })

	for _, input := range []string{"/memory open", "/memory edit"} {
		result := Handle(input, "read")
		if !result.Handled {
			t.Fatalf("expected %s to be handled", input)
		}
		if result.Action != ActionEditMemory {
			t.Fatalf("expected ActionEditMemory for %s, got %v", input, result.Action)
		}
		if want := filepath.Join(root, "AGENTS.md"); result.Data != want {
			t.Fatalf("Data = %q, want %q", result.Data, want)
		}
	}
}

func TestMemoryCompletion(t *testing.T) {
	got := Complete("/memory")
	if len(got) != 1 || got[0].Value != "/memory" {
		t.Fatalf("Complete(/memory) = %v, want the plain command", got)
	}
	got = Complete("/memory o")
	if len(got) != 1 || got[0].Value != "/memory open" {
		t.Fatalf("Complete(/memory o) = %v, want the open suggestion", got)
	}
}

// stubEffectContext satisfies EffectContext for command-level tests.
type stubEffectContext struct {
	mode string
}

func (s stubEffectContext) Mode() string                            { return s.mode }
func (s stubEffectContext) SetMode(string)                          {}
func (s stubEffectContext) Model() string                           { return "test-model" }
func (s stubEffectContext) Workspace() string                       { return "" }
func (s stubEffectContext) NewSession(string, string, string) error { return nil }
func (s stubEffectContext) ClearSession() error                     { return nil }
func (s stubEffectContext) RenameSession(string) error              { return nil }
func (s stubEffectContext) ListSessions() ([]SessionInfo, error)    { return nil, nil }
func (s stubEffectContext) SwitchSession(string) error              { return nil }
func (s stubEffectContext) SetAgent(string) error                   { return nil }
func (s stubEffectContext) OpenOverlay(string)                      {}
func (s stubEffectContext) CloseOverlay()                           {}
func (s stubEffectContext) SetInput(string)                         {}
func (s stubEffectContext) AppendLine(LineInfo)                     {}
func (s stubEffectContext) RefreshView()                            {}
func (s stubEffectContext) UpdateStatus()                           {}
func (s stubEffectContext) CloseSlashCompletion()                   {}
