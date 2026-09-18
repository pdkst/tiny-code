package tools

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// taskWaitDefault/taskWaitMax bound one task_output call. The default matches
// the segmented-wait convention (call again to keep waiting) and stays well
// under the agent's generic per-tool timeout.
const (
	taskWaitDefault = 60 * time.Second
	taskWaitMax     = 120 * time.Second
)

// TaskOutputTool collects reports of background sub-agent runs dispatched by
// sub_agent(run_in_background). It blocks up to timeout_sec waiting for the
// task, so the model can segment long waits into repeated calls.
type TaskOutputTool struct {
	sub *SubAgentTool
}

func (t *TaskOutputTool) Name() string { return "task_output" }

func (t *TaskOutputTool) Description() string {
	return "Fetch the report of a background sub-agent started with sub_agent. Waits up to timeout_sec (default 60) for the task to finish and returns its findings; if it is still running, returns progress so you can call again. Without task_id: when exactly one task is running, waits for it; otherwise lists all tasks with ids and status"
}

func (t *TaskOutputTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"task_id":     {Type: "string", Description: "Task id returned by sub_agent (e.g. \"sub-173...-1\"); omit to wait for the only running task or to list tasks"},
			"timeout_sec": {Type: "string", Description: "Seconds to wait for completion before returning progress (default 60, max 120)"},
		},
	}
}

func (t *TaskOutputTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	wait := taskWaitDefault
	if raw := strings.TrimSpace(input["timeout_sec"]); raw != "" {
		var secs int
		if _, err := fmt.Sscanf(raw, "%d", &secs); err == nil && secs > 0 {
			wait = time.Duration(secs) * time.Second
			if wait > taskWaitMax {
				wait = taskWaitMax
			}
		}
	}

	id := strings.TrimSpace(input["task_id"])
	if id == "" {
		running := t.sub.RunningTasks()
		switch {
		case len(running) == 1:
			id = running[0]
		case len(running) > 1:
			return ToolResult{Output: "several tasks are running: " + strings.Join(running, ", ") + ". Call task_output with a specific task_id, or fetch them one by one."}, nil
		default:
			return ToolResult{Output: describeTasks(t.sub.Tasks())}, nil
		}
	}

	task, ok := t.sub.GetTask(id)
	if !ok {
		known := describeTasks(t.sub.Tasks())
		if known == "" {
			return ToolResult{Output: "error: unknown task " + id + " (no background tasks recorded)", Failed: true}, nil
		}
		return ToolResult{Output: "error: unknown task " + id + ". Known tasks:\n" + known, Failed: true}, nil
	}

	// Wait up to the budget for completion; either way report the snapshot.
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-task.DoneCh():
	case <-timer.C:
	case <-ctx.Done():
		return ToolResult{Output: "error: " + ctx.Err().Error(), Failed: true}, nil
	}
	snap := task.snap()
	// A failed task is reported as a failed tool result so the model reacts
	// to it instead of quoting a broken report.
	return ToolResult{Output: describeTask(snap), Failed: snap.Status == "failed"}, nil
}

// describeTask renders one task snapshot for the model: status, elapsed and
// the report (or the failure reason), plus a re-poll hint while still running.
func describeTask(task SubAgentTask) string {
	switch task.Status {
	case "completed":
		return "task " + task.ID + " completed:\n" + task.Summary
	case "failed":
		out := "task " + task.ID + " failed: " + task.Err
		if task.Summary != "" {
			out += "\npartial report:\n" + task.Summary
		}
		return out
	default:
		elapsed := ""
		if task.Elapsed > 0 {
			elapsed = fmt.Sprintf(" · 已运行 %ds", int(task.Elapsed.Seconds()))
		}
		return fmt.Sprintf("task %s still running%s. Call task_output again to keep waiting; the live progress is also visible in the sub-agent pane.", task.ID, elapsed)
	}
}

// describeTasks renders the whole registry for listing; empty registry yields "".
func describeTasks(tasks []SubAgentTask) string {
	if len(tasks) == 0 {
		return "no background sub-agent tasks recorded"
	}
	lines := make([]string, 0, len(tasks))
	for _, task := range tasks {
		line := "- " + task.ID + " [" + task.Status + "]"
		if task.AgentType != "" {
			line += " [" + task.AgentType + "]"
		}
		line += " " + truncateTaskText(task.Task, 60)
		switch task.Status {
		case "completed":
			line += "\n  report: " + truncateTaskText(task.Summary, 200)
		case "failed":
			line += "\n  error: " + truncateTaskText(task.Err, 200)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// truncateTaskText shortens s for one listing line, CJK-safe via runes.
func truncateTaskText(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}
