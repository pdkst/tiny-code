package tools

import (
	"context"
	"errors"
	"testing"

	"tiny-code/internal/safety"
)

func TestSubAgentToolUsesDelegate(t *testing.T) {
	root := t.TempDir()
	sub := NewSubAgentTool(NewFileTool(safety.NewChecker(root, "read", nil, nil)))
	sub.Delegate = func(ctx context.Context, task string) (string, error) {
		return "report for " + task, nil
	}

	res, err := sub.Run(context.Background(), "investigate the flaky test")
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Status != "completed" || res.Summary != "report for investigate the flaky test" {
		t.Fatalf("unexpected result: %+v", res)
	}

	// Delegate errors surface to the caller instead of a canned success.
	sub.Delegate = func(ctx context.Context, task string) (string, error) {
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
