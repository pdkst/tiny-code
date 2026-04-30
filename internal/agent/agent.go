package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"tiny-code/internal/llm"
	"tiny-code/internal/logger"
	"tiny-code/internal/session"
	"tiny-code/internal/tools"
)

type Dependencies struct {
	Client   llm.Client
	Files    *tools.FileTool
	Shell    *tools.ShellTool
	SubAgent *tools.SubAgentTool
	Logger   *logger.Logger
}

type Agent struct {
	deps Dependencies
}

type ToolCall struct {
	Name      string
	Input     string
	Output    string
	Duration  time.Duration
	Succeeded bool
	Pending   *tools.PendingWrite
}

func New(deps Dependencies) *Agent {
	return &Agent{deps: deps}
}

func (a *Agent) Run(ctx context.Context, state *session.State, input string, onTool func(ToolCall), emit func(string) error) error {
	state.Append("user", input)

	if handled, err := a.tryTool(ctx, input, onTool, emit); handled || err != nil {
		if err != nil {
			state.Append("assistant", err.Error())
		}
		return err
	}

	var builder strings.Builder
	request := llm.Request{
		SystemPrompt: "You are tiny-code, a local coding assistant.",
		Model:        state.Model,
		MaxTokens:    4096,
		Temperature:  0.2,
		Messages:     toLLMMessages(state.Messages),
	}
	start := time.Now()
	err := a.deps.Client.Stream(ctx, request, func(event llm.Event) error {
		if event.Text != "" {
			builder.WriteString(event.Text)
			if err := emit(event.Text); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		a.deps.Logger.Errorf("llm stream failed after %s: %v", time.Since(start), err)
		return err
	}
	state.Append("assistant", builder.String())
	return nil
}

func (a *Agent) tryTool(ctx context.Context, input string, onTool func(ToolCall), emit func(string) error) (bool, error) {
	trimmed := strings.TrimSpace(input)
	parts := strings.SplitN(trimmed, " ", 2)
	if len(parts) == 0 {
		return false, nil
	}
	start := time.Now()
	record := func(name, in, out string, pending *tools.PendingWrite, err error) error {
		call := ToolCall{Name: name, Input: in, Output: out, Duration: time.Since(start), Succeeded: err == nil, Pending: pending}
		if onTool != nil {
			onTool(call)
		}
		a.deps.Logger.Infof("tool=%s success=%t duration=%s", name, err == nil, call.Duration)
		if out != "" {
			_ = emit(out)
		}
		return err
	}

	switch parts[0] {
	case "@list":
		files, err := a.deps.Files.ListFiles(a.deps.Files.Workspace())
		return true, record("list_files", trimmed, strings.Join(files, "\n"), nil, err)
	case "@read":
		if len(parts) < 2 {
			return true, record("read_file", trimmed, "", nil, fmt.Errorf("missing path"))
		}
		content, err := a.deps.Files.ReadFile(parts[1])
		return true, record("read_file", trimmed, content, nil, err)
	case "@search":
		if len(parts) < 2 {
			return true, record("search_text", trimmed, "", nil, fmt.Errorf("missing keyword"))
		}
		results, err := a.deps.Files.SearchText(ctx, a.deps.Files.Workspace(), parts[1])
		return true, record("search_text", trimmed, strings.Join(results, "\n"), nil, err)
	case "@write":
		if len(parts) < 2 {
			return true, record("write_file", trimmed, "", nil, fmt.Errorf("missing payload path|content"))
		}
		path, content, ok := tools.ParseWritePayload(parts[1])
		if !ok {
			return true, record("write_file", trimmed, "", nil, fmt.Errorf("invalid payload, use @write path|content"))
		}
		preview, err := a.deps.Files.PreviewWrite(path, content)
		pending := &tools.PendingWrite{Path: path, Content: content, Diff: preview.Diff}
		return true, record("write_file", trimmed, preview.Diff, pending, err)
	case "@edit":
		if len(parts) < 2 {
			return true, record("edit_file", trimmed, "", nil, fmt.Errorf("missing payload path|old|new"))
		}
		path, oldText, newText, ok := tools.ParseEditPayload(parts[1])
		if !ok {
			return true, record("edit_file", trimmed, "", nil, fmt.Errorf("invalid payload, use @edit path|old|new"))
		}
		preview, updated, err := a.deps.Files.PreviewEdit(path, oldText, newText)
		pending := &tools.PendingWrite{Path: path, Content: updated, Diff: preview.Diff}
		return true, record("edit_file", trimmed, preview.Diff, pending, err)
	case "@sh":
		if len(parts) < 2 {
			return true, record("run_shell", trimmed, "", nil, fmt.Errorf("missing command"))
		}
		result, err := a.deps.Shell.Run(ctx, parts[1])
		output := ""
		if result != nil {
			output = strings.TrimSpace(result.Stdout + "\n" + result.Stderr)
		}
		return true, record("run_shell", trimmed, output, nil, err)
	case "@subagent":
		if len(parts) < 2 {
			return true, record("subAgent", trimmed, "", nil, fmt.Errorf("missing task"))
		}
		result, err := a.deps.SubAgent.Run(ctx, parts[1])
		output := ""
		if result != nil {
			output = result.Summary
		}
		return true, record("subAgent", trimmed, output, nil, err)
	default:
		return false, nil
	}
}

func toLLMMessages(messages []session.Message) []llm.Message {
	result := make([]llm.Message, 0, len(messages))
	for _, msg := range messages {
		result = append(result, llm.Message{Role: msg.Role, Content: msg.Content})
	}
	return result
}
