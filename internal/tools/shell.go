package tools

import (
	"context"
	"fmt"
	"os/exec"
	"time"

	"tiny-code/internal/safety"
)

type ShellResult struct {
	Command string
	Stdout  string
	Stderr  string
	Code    int
}

type ShellTool struct {
	checker *safety.Checker
	timeout time.Duration
}

func NewShellTool(checker *safety.Checker, timeoutSeconds int) *ShellTool {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 30
	}
	return &ShellTool{checker: checker, timeout: time.Duration(timeoutSeconds) * time.Second}
}

func (t *ShellTool) Run(ctx context.Context, command string) (*ShellResult, error) {
	if err := t.checker.CheckOperation(safety.OperationExecute); err != nil {
		return nil, err
	}
	if err := t.checker.CheckShell(command); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = t.checker.Workspace
	stdout, err := cmd.Output()
	result := &ShellResult{Command: command, Stdout: string(stdout)}
	if err == nil {
		return result, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		result.Stderr = string(exitErr.Stderr)
		result.Code = exitErr.ExitCode()
		return result, fmt.Errorf("shell command failed: %w", err)
	}
	return result, err
}
