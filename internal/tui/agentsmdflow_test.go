package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tiny-code/internal/session"
	"tiny-code/internal/slash"
)

func TestSlashInitSubmitsPromptThroughAgent(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())

	result := slash.Handle("/init", "read")
	updated, _ := model.handleSlashResult("/init", result)
	next := updated.(Model)
	if !next.busy {
		t.Fatal("expected the agent to run after /init")
	}
	var sawCommand, sawTip, sawPrompt bool
	for _, line := range manager.CurrentLines() {
		switch line.Type {
		case "slash":
			if line.Content == "/init" {
				sawCommand = true
			} else if strings.Contains(line.Content, "/mode write") {
				// read mode warns that the write will be denied
				sawTip = true
			}
		case "user":
			if strings.Contains(line.Content, "AGENTS.md") {
				sawPrompt = true
			}
		}
	}
	if !sawCommand || !sawPrompt || !sawTip {
		t.Fatalf("expected /init line, read-mode hint and generated prompt, got %+v", manager.CurrentLines())
	}
}

func TestSlashCompactSetsBusyAndRendersSummary(t *testing.T) {
	state := session.NewState("read", "model", "/tmp/workspace")
	state.Append("user", "hello")
	state.Append("assistant", "world")
	manager := newStubManager()
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())

	result := slash.Handle("/compact", "read")
	updated, _ := model.handleSlashResult("/compact", result)
	next := updated.(Model)
	if !next.busy {
		t.Fatal("expected busy while compacting")
	}

	// Simulate the event pump delivering the finished compaction.
	updated2, _ := next.Update(compactMsg{summary: "earlier: greeted", from: 2})
	final := updated2.(Model)
	if final.busy {
		t.Fatal("expected busy to clear after compaction")
	}
	var sawCompact bool
	for _, line := range manager.CurrentLines() {
		if line.Type == "compact" && line.Content == "earlier: greeted" {
			sawCompact = true
		}
	}
	if !sawCompact {
		t.Fatalf("expected a compact line with the summary, got %+v", manager.CurrentLines())
	}
}

func TestRunLineModeCompactAndInit(t *testing.T) {
	root := t.TempDir()
	state := session.NewState("read", "model", root)
	state.Append("user", "hello")
	state.Append("assistant", "world")
	store := session.NewStore(root)
	manager := newStubManager()
	inputFile := filepath.Join(root, "input.txt")
	outputFile := filepath.Join(root, "output.txt")
	if err := os.WriteFile(inputFile, []byte("/compact\n/init\n/exit\n"), 0o644); err != nil {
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

	if err := RunLineMode(context.Background(), stubRunner{}, manager, store, &testApplier{}, state, testConfig(), in, out); err != nil {
		t.Fatalf("RunLineMode returned error: %v", err)
	}
	output, err := os.ReadFile(outputFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(output)
	if !strings.Contains(text, "compacted 2 messages into a summary") {
		t.Fatalf("expected compaction report, got:\n%s", text)
	}
	// /init falls through to a normal agent turn: stubRunner echoes "ok".
	if !strings.Contains(text, "ok") {
		t.Fatalf("expected the init prompt to run through the agent, got:\n%s", text)
	}
	// stubRunner.Run does not append to state, so only the compaction summary remains.
	if len(state.Messages) != 1 || !strings.Contains(state.Messages[0].Content, "compacted summary") {
		t.Fatalf("state messages after compact = %+v, want the single summary", state.Messages)
	}
}
