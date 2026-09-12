package tools

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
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
	// `sh -c` spawns child processes that inherit the stdout pipe. Killing sh
	// on timeout does not close that pipe, so Output() would block forever on
	// a child that keeps running (the classic frozen-UI bug). Put the command
	// in its own process group and kill the whole group on cancel, plus a
	// WaitDelay backstop for any survivor still holding the pipe.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	cmd.WaitDelay = 3 * time.Second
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
