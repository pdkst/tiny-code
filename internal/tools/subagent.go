package tools

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

type SubAgentResult struct {
	Summary string
	Status  string
}

// SubAgentTask is a point-in-time snapshot of a background sub-agent run,
// safe to copy around for display and polling.
type SubAgentTask struct {
	ID        string
	Task      string
	AgentType string // subagent_type the run was dispatched with ("" = default)
	Status    string // running | completed | failed
	Summary   string
	Err       string
	Started   time.Time
	Elapsed   time.Duration // live for running tasks, frozen at snapshot otherwise
}

// taskHandle is the live registry entry for one background run. Fields are
// written once by Finish (from the agent goroutine) and read by waiters via
// snapshot; mu keeps that handoff race-free.
type taskHandle struct {
	mu       sync.Mutex
	snapshot SubAgentTask
	done     chan struct{}
}

func newTaskHandle(id, task, agentType string) *taskHandle {
	return &taskHandle{
		snapshot: SubAgentTask{ID: id, Task: task, AgentType: agentType, Status: "running", Started: time.Now()},
		done:     make(chan struct{}),
	}
}

// DoneCh exposes the completion signal for selective waits.
func (h *taskHandle) DoneCh() <-chan struct{} { return h.done }

// Done reports whether the task has finished.
func (h *taskHandle) Done() bool {
	select {
	case <-h.done:
		return true
	default:
		return false
	}
}

// Finish records the outcome and wakes waiters. Idempotent: the first call wins.
func (h *taskHandle) Finish(summary string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	select {
	case <-h.done:
		return // already finished
	default:
	}
	if err != nil {
		h.snapshot.Status = "failed"
		h.snapshot.Err = err.Error()
		if strings.TrimSpace(summary) != "" {
			h.snapshot.Summary = summary
		}
	} else {
		h.snapshot.Status = "completed"
		h.snapshot.Summary = summary
	}
	close(h.done)
}

// snap copies the current state, freezing elapsed for finished tasks.
func (h *taskHandle) snap() SubAgentTask {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.snapshot
	if out.Status == "running" {
		out.Elapsed = time.Since(out.Started)
	}
	return out
}

// maxTrackedTasks caps the registry so a long session can't grow it forever;
// the oldest finished tasks are pruned first.
const maxTrackedTasks = 50

type SubAgentTool struct {
	files *FileTool
	// Delegate runs the task in an isolated agent loop and returns the
	// sub-agent's final report. agentType selects a definition from the agent
	// pool ("" = the built-in default sub-agent). The agent package wires it
	// per run when an LLM client is available; when nil, Run falls back to the
	// lightweight in-process helpers below so manual @subagent still works
	// without a model.
	Delegate func(ctx context.Context, task, agentType string) (string, error)
	// StartBackground, wired by the agent alongside Delegate, dispatches a
	// delegated run without blocking: it registers a task, launches the run in
	// a goroutine and returns the task id immediately. The model collects the
	// report later via task_output. nil = background dispatch unavailable
	// (sub_agent then always runs synchronously).
	StartBackground func(ctx context.Context, task, agentType string) (string, error)

	mu        sync.Mutex
	tasks     map[string]*taskHandle
	taskOrder []string // registration order, oldest first
}

func NewSubAgentTool(files *FileTool) *SubAgentTool {
	return &SubAgentTool{files: files}
}

// StartTask registers a background task under a caller-chosen id (the same id
// the TUI uses to link the tool line to its replay pane).
func (t *SubAgentTool) StartTask(id, task, agentType string) *taskHandle {
	handle := newTaskHandle(id, task, agentType)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tasks == nil {
		t.tasks = make(map[string]*taskHandle)
	}
	t.tasks[id] = handle
	t.taskOrder = append(t.taskOrder, id)
	t.pruneLocked()
	return handle
}

// pruneLocked drops the oldest finished tasks once the registry is full.
func (t *SubAgentTool) pruneLocked() {
	for len(t.taskOrder) > maxTrackedTasks {
		oldest := t.taskOrder[0]
		task := t.tasks[oldest]
		if task != nil && !task.Done() {
			return // never drop a running task; wait for the next registration
		}
		delete(t.tasks, oldest)
		t.taskOrder = t.taskOrder[1:]
	}
}

// GetTask returns the live handle for id.
func (t *SubAgentTool) GetTask(id string) (*taskHandle, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	handle, ok := t.tasks[id]
	return handle, ok
}

// Tasks snapshots the registry, newest first.
func (t *SubAgentTool) Tasks() []SubAgentTask {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]SubAgentTask, 0, len(t.taskOrder))
	for i := len(t.taskOrder) - 1; i >= 0; i-- {
		if handle, ok := t.tasks[t.taskOrder[i]]; ok {
			out = append(out, handle.snap())
		}
	}
	return out
}

// RunningTasks lists ids of tasks that have not finished yet.
func (t *SubAgentTool) RunningTasks() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []string
	for _, id := range t.taskOrder {
		if handle, ok := t.tasks[id]; ok && !handle.Done() {
			out = append(out, id)
		}
	}
	return out
}

func (t *SubAgentTool) Run(ctx context.Context, task string) (*SubAgentResult, error) {
	return t.RunType(ctx, task, "")
}

// RunType is Run with an explicit subagent_type selecting the agent
// definition to run the task with.
func (t *SubAgentTool) RunType(ctx context.Context, task, agentType string) (*SubAgentResult, error) {
	if t.Delegate != nil {
		summary, err := t.Delegate(ctx, task, agentType)
		if err != nil {
			return nil, err
		}
		return &SubAgentResult{Status: "completed", Summary: summary}, nil
	}
	lower := strings.ToLower(task)
	if strings.Contains(lower, "list") || strings.Contains(lower, "文件") {
		files, err := t.files.ListFiles(t.files.checker.Workspace)
		if err != nil {
			return nil, err
		}
		return &SubAgentResult{Status: "completed", Summary: fmt.Sprintf("subAgent listed %d entries", len(files))}, nil
	}
	if strings.Contains(lower, "search") || strings.Contains(lower, "查找") {
		results, err := t.files.Grep(ctx, t.files.checker.Workspace, "package", "*.go", GrepOptions{})
		if err != nil {
			return nil, err
		}
		return &SubAgentResult{Status: "completed", Summary: fmt.Sprintf("subAgent found %d matching files", len(results))}, nil
	}
	return &SubAgentResult{Status: "completed", Summary: "subAgent completed delegated task within current workspace constraints"}, nil
}
