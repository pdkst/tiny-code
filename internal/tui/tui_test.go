package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tiny-code/internal/agent"
	"tiny-code/internal/session"
	"tiny-code/internal/tools"
)

type stubRunner struct {
	calls []agent.ToolCall
}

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

func TestRunLineModeAppliesPendingWrite(t *testing.T) {
	root := t.TempDir()
	state := session.NewState("write", "model", root)
	store := session.NewStore(root)
	checker := tools.NewFileTool(nil)
	_ = checker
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

	if err := RunLineMode(context.Background(), stubRunner{}, store, applier, state, in, out); err != nil {
		t.Fatalf("RunLineMode returned error: %v", err)
	}
	if applier.path == "" || applier.content != "updated\n" {
		t.Fatalf("expected pending write to be applied, got path=%q content=%q", applier.path, applier.content)
	}
	data, err := os.ReadFile(outputFile)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !strings.Contains(string(data), "apply diff? input y/n") {
		t.Fatalf("expected diff prompt in output, got %q", string(data))
	}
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
