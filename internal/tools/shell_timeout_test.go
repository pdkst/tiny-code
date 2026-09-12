package tools

import (
	"context"
	"testing"
	"time"

	"tiny-code/internal/safety"
)

// TestShellTimeoutKillsProcessGroup reproduces the frozen-UI bug: a command
// whose children outlive the shell (and keep the stdout pipe open) used to
// block Output() forever after the context deadline. The process-group kill
// must end the call shortly after the timeout.
func TestShellTimeoutKillsProcessGroup(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns real processes")
	}
	root := t.TempDir()
	checker := safety.NewChecker(root, "bypass", nil, nil)
	shell := NewShellTool(checker, 1)
	start := time.Now()
	result, err := shell.Run(context.Background(), "sleep 30 & sleep 30")
	elapsed := time.Since(start)
	if elapsed > 10*time.Second {
		t.Fatalf("shell.Run blocked %s past the 1s timeout", elapsed)
	}
	if err == nil {
		t.Fatalf("expected timeout error, got result %+v", result)
	}
}
