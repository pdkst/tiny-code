package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"tiny-code/internal/safety"
)

func TestSubAgentToolUsesDelegate(t *testing.T) {
	root := t.TempDir()
	sub := NewSubAgentTool(NewFileTool(safety.NewChecker(root, "read", nil, nil)))
	sub.Delegate = func(ctx context.Context, task, agentType string) (string, error) {
		return "report for " + task, nil
	}

	res, err := sub.Run(context.Background(), "investigate the flaky test")
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Status != "completed" || res.Summary != "report for investigate the flaky test" {
		t.Fatalf("unexpected result: %+v", res)
	}

	// RunType passes the subagent_type through to the delegate.
	var gotType string
	sub.Delegate = func(ctx context.Context, task, agentType string) (string, error) {
		gotType = agentType
		return "typed report", nil
	}
	if _, err := sub.RunType(context.Background(), "x", "explore"); err != nil {
		t.Fatalf("RunType returned error: %v", err)
	}
	if gotType != "explore" {
		t.Fatalf("expected agentType explore, got %q", gotType)
	}

	// Delegate errors surface to the caller instead of a canned success.
	sub.Delegate = func(ctx context.Context, task, agentType string) (string, error) {
		return "", errors.New("boom")
	}
	if _, err := sub.Run(context.Background(), "anything"); err == nil {
		t.Fatal("expected delegate error to propagate")
	}
}

func TestSubAgentToolFallbackWithoutDelegate(t *testing.T) {
	root := t.TempDir()
	sub := NewSubAgentTool(NewFileTool(safety.NewChecker(root, "read", nil, nil)))

	// No delegate wired (no LLM client): keyword helpers keep @subagent usable.
	res, err := sub.Run(context.Background(), "just do something")
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Summary == "" {
		t.Fatal("expected fallback summary")
	}
}

func TestSubAgentTool2BackgroundDispatch(t *testing.T) {
	root := t.TempDir()
	sub := NewSubAgentTool(NewFileTool(safety.NewChecker(root, "read", nil, nil)))
	var dispatched string
	sub.StartBackground = func(ctx context.Context, task, agentType string) (string, error) {
		dispatched = task
		handle := sub.StartTask("sub-1", task, agentType)
		go handle.Finish("background report", nil)
		return "sub-1", nil
	}
	tool := &SubAgentTool2{sub: sub}

	// Default path: dispatch returns the task id at once.
	res, err := tool.Execute(context.Background(), map[string]string{"task": "scan the tree"})
	if err != nil {
		t.Fatalf("dispatch returned error: %v", err)
	}
	if dispatched != "scan the tree" {
		t.Fatalf("StartBackground not called with the task, got %q", dispatched)
	}
	if !strings.Contains(res.Output, "sub-1") || !strings.Contains(res.Output, "task_output") {
		t.Fatalf("dispatch result should carry the task id and collection hint, got %q", res.Output)
	}

	// Explicit sync path blocks on Delegate.
	sub.Delegate = func(ctx context.Context, task, agentType string) (string, error) {
		return "sync report", nil
	}
	res, err = tool.Execute(context.Background(), map[string]string{"task": "manual", "run_in_background": "false"})
	if err != nil {
		t.Fatalf("sync execute returned error: %v", err)
	}
	if res.Output != "sync report" {
		t.Fatalf("sync path should return the report, got %q", res.Output)
	}

	// Missing task input fails fast in both paths.
	res, _ = tool.Execute(context.Background(), map[string]string{})
	if !res.Failed {
		t.Fatal("missing task should fail")
	}
}

func TestTaskOutputWaitsAndReports(t *testing.T) {
	root := t.TempDir()
	sub := NewSubAgentTool(NewFileTool(safety.NewChecker(root, "read", nil, nil)))
	handle := sub.StartTask("sub-x", "do things", "")
	go func() {
		time.Sleep(20 * time.Millisecond)
		handle.Finish("all done: found 3 files", nil)
	}()
	tool := &TaskOutputTool{sub: sub}
	res, err := tool.Execute(context.Background(), map[string]string{"task_id": "sub-x", "timeout_sec": "2"})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if !strings.Contains(res.Output, "completed") || !strings.Contains(res.Output, "all done") {
		t.Fatalf("expected the finished report, got %q", res.Output)
	}
}

func TestTaskOutputTimesOutAndLists(t *testing.T) {
	root := t.TempDir()
	sub := NewSubAgentTool(NewFileTool(safety.NewChecker(root, "read", nil, nil)))
	handle := sub.StartTask("sub-y", "long task", "")
	tool := &TaskOutputTool{sub: sub}

	// Single running task: omitted task_id waits for it and reports progress.
	res, err := tool.Execute(context.Background(), map[string]string{"timeout_sec": "1"})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if !strings.Contains(res.Output, "still running") || !strings.Contains(res.Output, "sub-y") {
		t.Fatalf("expected a still-running progress report, got %q", res.Output)
	}

	// Unknown id lists the known tasks instead of failing silently.
	handle.Finish("", errors.New("blew up"))
	res, _ = tool.Execute(context.Background(), map[string]string{"task_id": "sub-z"})
	if !res.Failed || !strings.Contains(res.Output, "sub-y") {
		t.Fatalf("unknown task should fail and list known ones, got failed=%v out=%q", res.Failed, res.Output)
	}

	// After completion the report (including the failure) comes back.
	res, _ = tool.Execute(context.Background(), map[string]string{"task_id": "sub-y"})
	if !res.Failed || !strings.Contains(res.Output, "blew up") {
		t.Fatalf("failed task should surface its error, got %q", res.Output)
	}
}
