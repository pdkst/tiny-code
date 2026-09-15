package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"tiny-code/internal/config"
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
	Registry *tools.Registry
	Logger   *logger.Logger
	// SystemPrompt returns the active agent persona's prompt. Re-evaluated per
	// round so /agent switching takes effect without restarting; when nil (or
	// empty) the built-in default persona is used.
	SystemPrompt func() string
	// Generation parameters resolved from config; fall back to sane defaults
	// when unset so the agent still works in tests and minimal assemblies.
	MaxTokens   int
	Temperature float64
}

// SubAgentSystemPrompt frames delegated work: investigate read-only, report back.
const SubAgentSystemPrompt = "You are a sub-agent given one focused task by the main agent. Investigate it using the read-only tools (list_files, read_file, grep, glob, allowlisted shell commands) and finish with a concise report that directly answers the task. You cannot write or edit files — report your findings so the main agent can act on them."

// compactSystemPrompt and compactInstruction drive /compact: the whole
// conversation is replayed to the model without tools and replaced by the
// resulting summary.
const compactSystemPrompt = "You are a conversation compaction assistant. Summarize the conversation you are given so a coding assistant can continue the work with no other context."

const compactInstruction = `Summarize the conversation above. Include:
1. The user's overall request and any clarifications or constraints they stated.
2. What has been done so far: files created/modified/deleted, commands run, key results found.
3. Current state: what was just happening and what remains to be done.
4. Important file paths, decisions, and any errors hit and how they were resolved.

Be factual and concise; keep file paths, commands and identifiers verbatim.`

type Agent struct {
	deps Dependencies
	// systemPrompt is the fallback persona prompt, replaced per round by
	// deps.SystemPrompt() when one is wired.
	systemPrompt string
}

type ToolCall struct {
	Name      string
	Input     string
	Output    string
	Duration  time.Duration
	Succeeded bool
	Pending   *tools.PendingWrite
	// SubAgentID links a sub_agent tool call to its replay pane in the TUI.
	SubAgentID string
	// SubAgentAsync marks a sub_agent call that only dispatched a background
	// run (the TUI must not finalize the pane on this tool message — the run
	// is still streaming into it).
	SubAgentAsync bool
}

// SubAgentEvent is a streamed progress event from a delegated sub-agent run,
// tunneled to the TUI through the emit channel with a "\x00subagent:" prefix.
type SubAgentEvent struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // start | thinking | text | tool | error | done
	Task       string `json:"task,omitempty"`
	Text       string `json:"text,omitempty"`
	ToolName   string `json:"toolName,omitempty"`
	ToolInput  string `json:"toolInput,omitempty"`
	ToolOutput string `json:"toolOutput,omitempty"`
	Failed     bool   `json:"failed,omitempty"`
	// Background marks a run dispatched with run_in_background: it outlives
	// the dispatching tool call (and possibly the whole agent turn), so the
	// TUI keeps its pane alive past doneMsg and announces completion.
	Background bool `json:"bg,omitempty"`
}

// subAgentEventPrefix marks emit chunks that carry a sub-agent progress event.
const subAgentEventPrefix = "\x00subagent:"

// toolTimeout bounds a single tool execution so a hung tool (shell children
// holding pipes, a stuck MCP server) can never stall the whole run; sub-agent
// delegations run longer because they contain a whole agentic loop.
const (
	toolTimeout         = 3 * time.Minute
	subAgentToolTimeout = 10 * time.Minute
)

func New(deps Dependencies) *Agent {
	if deps.MaxTokens <= 0 {
		deps.MaxTokens = 8192
	}
	if deps.Temperature <= 0 {
		deps.Temperature = 0.2
	}
	return &Agent{deps: deps, systemPrompt: config.DefaultSystemPrompt}
}

func (a *Agent) Run(ctx context.Context, state *session.State, input string, onTool func(ToolCall), emit func(string) error) error {
	state.Append("user", input)

	// Backward-compatible: try @-prefix / !-prefix manual tool invocation first
	if handled, err := a.tryTool(ctx, input, onTool, emit); handled || err != nil {
		if err != nil {
			state.Append("assistant", err.Error())
		}
		return err
	}

	return a.runAgenticLoop(ctx, state, onTool, emit)
}

// Continue resumes the agentic loop after a pending write is resolved.
// Unlike Run, it does not add a new user message — the state already contains
// the updated tool result from the pending write resolution.
func (a *Agent) Continue(ctx context.Context, state *session.State, onTool func(ToolCall), emit func(string) error) error {
	return a.runAgenticLoop(ctx, state, onTool, emit)
}

// Compact replaces the conversation with a single summary message produced by
// the model, freeing context for new turns. The summary is also returned for
// display. The system prompt is a dedicated compaction persona — agent
// personas and workspace instructions are irrelevant to summarization.
func (a *Agent) Compact(ctx context.Context, state *session.State) (string, error) {
	if a.deps.Client == nil {
		return "", fmt.Errorf("llm client not available")
	}
	if len(state.Messages) == 0 {
		return "", fmt.Errorf("nothing to compact: the conversation is empty")
	}
	messages := toLLMMessages(state.Messages)
	messages = append(messages, llm.TextMessage("user", compactInstruction))
	resp, err := a.deps.Client.Stream(ctx, llm.Request{
		SystemPrompt: compactSystemPrompt,
		Model:        state.Model,
		MaxTokens:    a.deps.MaxTokens,
		Temperature:  a.deps.Temperature,
		Messages:     messages,
	}, func(llm.Event) error { return nil })
	if err != nil {
		return "", err
	}
	summary := ""
	if resp != nil {
		summary = strings.TrimSpace(resp.TextContent)
	}
	if summary == "" {
		return "", fmt.Errorf("compaction produced an empty summary")
	}
	state.Messages = []session.Message{{
		Role:      "user",
		Content:   "This conversation was compacted. Summary of everything before this point:\n\n" + summary,
		CreatedAt: time.Now(),
	}}
	state.UpdatedAt = time.Now()
	return summary, nil
}

func (a *Agent) runAgenticLoop(ctx context.Context, state *session.State, onTool func(ToolCall), emit func(string) error) error {
	// Bind sub-agent delegation to this run so delegated tasks inherit the
	// session's model. Runs are serialized (TUI busy flag / line mode), so the
	// shared SubAgentTool never sees concurrent bindings — background runs
	// keep the closures they captured at dispatch time.
	var curSubID string
	var curSubAsync bool
	var subSeq int
	if a.deps.SubAgent != nil {
		a.deps.SubAgent.Delegate = func(taskCtx context.Context, task string) (string, error) {
			subSeq++
			id := fmt.Sprintf("sub-%d-%d", time.Now().UnixNano(), subSeq)
			curSubID = id
			curSubAsync = false
			emitEvent := func(ev SubAgentEvent) error {
				ev.ID = id
				data, err := json.Marshal(ev)
				if err != nil {
					return nil
				}
				return emit(subAgentEventPrefix + string(data))
			}
			return a.runSubAgent(taskCtx, state, task, false, emitEvent)
		}
		a.deps.SubAgent.StartBackground = func(taskCtx context.Context, task string) (string, error) {
			subSeq++
			id := fmt.Sprintf("sub-%d-%d", time.Now().UnixNano(), subSeq)
			curSubID = id
			curSubAsync = true
			emitEvent := func(ev SubAgentEvent) error {
				ev.ID = id
				data, err := json.Marshal(ev)
				if err != nil {
					return nil
				}
				return emit(subAgentEventPrefix + string(data))
			}
			handle := a.deps.SubAgent.StartTask(id, task)
			// The dispatching tool call returns at once, so taskCtx is
			// canceled when executeToolCall returns — decouple the background
			// run with its own timeout (interrupting the main run with Esc
			// still cancels everything through the run's parent ctx).
			runCtx, cancel := context.WithTimeout(context.WithoutCancel(taskCtx), subAgentToolTimeout)
			go func() {
				defer cancel()
				summary, err := a.runSubAgent(runCtx, state, task, true, emitEvent)
				handle.Finish(summary, err)
			}()
			return id, nil
		}
	}
	// Tag sub_agent tool calls with the pane id the Delegate generated so the
	// TUI can link the main-view tool line to the sub-agent replay.
	realOnTool := onTool
	if realOnTool == nil {
		realOnTool = func(ToolCall) {}
	}
	hookedOnTool := func(call ToolCall) {
		if call.Name == "sub_agent" && curSubID != "" {
			call.SubAgentID = curSubID
			call.SubAgentAsync = curSubAsync
		}
		curSubID = ""
		curSubAsync = false
		realOnTool(call)
	}
	// Build tool definitions from Registry
	toolDefs := a.buildToolDefs()

	// Agentic loop (max 10 rounds)
	const maxRounds = 10
	for round := 0; round < maxRounds; round++ {
		var textBuilder strings.Builder
		var thinkingBuilder strings.Builder
		prompt := a.systemPrompt
		if a.deps.SystemPrompt != nil {
			if custom := a.deps.SystemPrompt(); strings.TrimSpace(custom) != "" {
				prompt = custom
			}
		}
		request := llm.Request{
			SystemPrompt: prompt,
			Model:        state.Model,
			MaxTokens:    a.deps.MaxTokens,
			Temperature:  a.deps.Temperature,
			Messages:     toLLMMessages(state.Messages),
			Tools:        toolDefs,
		}
		start := time.Now()
		resp, err := a.deps.Client.Stream(ctx, request, func(event llm.Event) error {
			if event.Thinking != "" {
				thinkingBuilder.WriteString(event.Thinking)
				if err := emit("\x00thinking:" + event.Thinking); err != nil {
					return err
				}
			}
			if event.Text != "" {
				textBuilder.WriteString(event.Text)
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

		// No tool calls — save text response and exit loop
		if resp == nil || len(resp.ToolCalls) == 0 {
			text := textBuilder.String()
			if resp != nil && resp.TextContent != "" {
				text = resp.TextContent
			}
			thinking := thinkingBuilder.String()
			if resp != nil && resp.ThinkingContent != "" {
				thinking = resp.ThinkingContent
			}
			if thinking != "" {
				state.AppendWithThinking("assistant", text, thinking)
			} else {
				state.Append("assistant", text)
			}
			return nil
		}

		// Has tool calls — save assistant text + tool_use blocks
		text := textBuilder.String()
		if resp != nil && resp.TextContent != "" {
			text = resp.TextContent
		}
		thinking := thinkingBuilder.String()
		if resp != nil && resp.ThinkingContent != "" {
			thinking = resp.ThinkingContent
		}
		toolCallRecords := make([]session.ToolCallRecord, 0, len(resp.ToolCalls))
		for _, tc := range resp.ToolCalls {
			toolCallRecords = append(toolCallRecords, session.ToolCallRecord{ID: tc.ID, Name: tc.Name, Input: tc.Input})
		}
		if thinking != "" {
			state.AppendToolCallsWithThinking(text, thinking, toolCallRecords)
		} else {
			state.AppendToolCalls(text, toolCallRecords)
		}

		// Execute each tool call
		pendingWrite := false
		for _, tc := range resp.ToolCalls {
			result, pending, err := a.executeToolCall(ctx, tc, hookedOnTool)
			output := result
			isError := false
			if err != nil {
				output = err.Error()
				isError = true
			}
			state.AppendToolResult(tc.ID, tc.Name, output, isError)

			if pending != nil {
				pendingWrite = true
			}
		}

		// If there's a pending write (write/edit awaiting user confirmation), break the loop
		if pendingWrite {
			return nil
		}

		// Continue loop — tool results are already in state, next iteration will send them to model
	}
	// Exhausted rounds
	state.Append("assistant", "Reached maximum tool call rounds.")
	return nil
}

// runSubAgent executes a delegated task in an isolated agent loop: its own
// message history, a read-only toolset (no sub_agent recursion, no writes) and
// a sub-agent system prompt. The final assistant message is returned as the
// report the parent sees as the tool result. When emitEvent is non-nil, the
// sub-agent's progress (thinking, text, tool calls) is streamed out so the TUI
// can replay it in a side pane; background runs are marked in the start event
// so the TUI keeps their pane alive across the dispatching turn.
func (a *Agent) runSubAgent(ctx context.Context, parent *session.State, task string, background bool, emitEvent func(SubAgentEvent) error) (string, error) {
	if emitEvent != nil {
		_ = emitEvent(SubAgentEvent{Kind: "start", Task: task, Background: background})
	}
	defer func() {
		if emitEvent != nil {
			_ = emitEvent(SubAgentEvent{Kind: "done"})
		}
	}()
	if a.deps.Client == nil {
		return "", fmt.Errorf("llm client not available")
	}
	if a.deps.Registry == nil {
		return "", fmt.Errorf("tool registry not available")
	}
	sub := &Agent{
		deps: Dependencies{
			Client:      a.deps.Client,
			Registry:    a.deps.Registry.Without("sub_agent", "task_output", "write_file", "edit_file", "mkdir", "move", "delete"),
			Logger:      a.deps.Logger,
			MaxTokens:   a.deps.MaxTokens,
			Temperature: a.deps.Temperature,
		},
		systemPrompt: SubAgentSystemPrompt,
	}
	state := session.NewState("read", parent.Model, parent.Workspace)
	state.Append("user", task)
	var reportErr error
	onTool := func(call ToolCall) {}
	if emitEvent != nil {
		onTool = func(call ToolCall) {
			_ = emitEvent(SubAgentEvent{
				Kind:       "tool",
				ToolName:   call.Name,
				ToolInput:  call.Input,
				ToolOutput: call.Output,
				Failed:     !call.Succeeded,
			})
		}
	}
	emit := func(string) error { return nil }
	if emitEvent != nil {
		emit = func(chunk string) error {
			if strings.HasPrefix(chunk, "\x00thinking:") {
				return emitEvent(SubAgentEvent{Kind: "thinking", Text: strings.TrimPrefix(chunk, "\x00thinking:")})
			}
			return emitEvent(SubAgentEvent{Kind: "text", Text: chunk})
		}
	}
	if err := sub.runAgenticLoop(ctx, state, onTool, emit); err != nil {
		reportErr = err
		if emitEvent != nil {
			_ = emitEvent(SubAgentEvent{Kind: "error", Text: err.Error()})
		}
	}
	for i := len(state.Messages) - 1; i >= 0; i-- {
		msg := state.Messages[i]
		if msg.Role == "assistant" && strings.TrimSpace(msg.Content) != "" {
			return msg.Content, reportErr
		}
	}
	if reportErr != nil {
		return "sub-agent failed", reportErr
	}
	return "sub-agent finished without a report", nil
}

func (a *Agent) tryTool(ctx context.Context, input string, onTool func(ToolCall), emit func(string) error) (bool, error) {
	trimmed := strings.TrimSpace(input)

	// Handle ! prefix for shell commands (e.g., "!git status")
	if strings.HasPrefix(trimmed, "!") {
		command := strings.TrimSpace(strings.TrimPrefix(trimmed, "!"))
		if command == "" {
			start := time.Now()
			call := ToolCall{Name: "run_shell", Input: trimmed, Output: "", Duration: time.Since(start), Succeeded: false}
			if onTool != nil {
				onTool(call)
			}
			_ = emit("error: missing command")
			return true, fmt.Errorf("missing command")
		}
		start := time.Now()
		result, err := a.deps.Shell.Run(ctx, command)
		output := ""
		if result != nil {
			output = strings.TrimSpace(result.Stdout + "\n" + result.Stderr)
		}
		call := ToolCall{Name: "run_shell", Input: trimmed, Output: output, Duration: time.Since(start), Succeeded: err == nil}
		if onTool != nil {
			onTool(call)
		}
		a.deps.Logger.Infof("tool=%s success=%t duration=%s", "run_shell", err == nil, call.Duration)
		if output != "" {
			_ = emit(output)
		}
		return true, err
	}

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
			return true, record("grep", trimmed, "", nil, fmt.Errorf("missing keyword"))
		}
		results, err := a.deps.Files.Grep(ctx, a.deps.Files.Workspace(), parts[1], "", tools.GrepOptions{})
		return true, record("grep", trimmed, strings.Join(results, "\n"), nil, err)
	case "@write":
		if len(parts) < 2 {
			return true, record("write_file", trimmed, "", nil, fmt.Errorf("missing payload path|content"))
		}
		path, content, ok := tools.ParseWritePayload(parts[1])
		if !ok {
			return true, record("write_file", trimmed, "", nil, fmt.Errorf("invalid payload, use @write path|content"))
		}
		preview, isNew, err := a.deps.Files.PreviewWrite(path, content)
		pending := &tools.PendingWrite{Path: path, Content: content, Diff: preview.Diff, IsNew: isNew}
		return true, record("write_file", trimmed, preview.Diff, pending, err)
	case "@edit":
		if len(parts) < 2 {
			return true, record("edit_file", trimmed, "", nil, fmt.Errorf("missing payload path|old|new"))
		}
		path, oldText, newText, ok := tools.ParseEditPayload(parts[1])
		if !ok {
			return true, record("edit_file", trimmed, "", nil, fmt.Errorf("invalid payload, use @edit path|old|new"))
		}
		preview, updated, err := a.deps.Files.PreviewEdit(path, oldText, newText, false)
		pending := &tools.PendingWrite{Path: path, Content: updated, Diff: preview.Diff}
		return true, record("edit_file", trimmed, preview.Diff, pending, err)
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
		// Message with tool calls (assistant)
		if len(msg.ToolCalls) > 0 {
			blocks := make([]llm.ContentBlock, 0, len(msg.ToolCalls)+1)
			if msg.Content != "" {
				blocks = append(blocks, llm.ContentBlock{Type: "text", Text: msg.Content})
			}
			for _, tc := range msg.ToolCalls {
				blocks = append(blocks, llm.ContentBlock{Type: "tool_use", ID: tc.ID, Name: tc.Name, Input: tc.Input})
			}
			result = append(result, llm.Message{Role: "assistant", Content: blocks})
			continue
		}
		// Message with tool result (user)
		if msg.ToolResult != nil {
			result = append(result, llm.ToolResultMessage(msg.ToolResult.ToolUseID, msg.ToolResult.Content, msg.ToolResult.IsError))
			continue
		}
		// Plain text message
		result = append(result, llm.TextMessage(msg.Role, msg.Content))
	}
	return result
}

func (a *Agent) buildToolDefs() []llm.ToolDef {
	if a.deps.Registry == nil {
		return nil
	}
	allTools := a.deps.Registry.All()
	defs := make([]llm.ToolDef, 0, len(allTools))
	for _, t := range allTools {
		defs = append(defs, llm.ToolDef{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  t.Parameters().ToolDefJSON(),
		})
	}
	return defs
}

func (a *Agent) executeToolCall(ctx context.Context, tc llm.ToolCallEvent, onTool func(ToolCall)) (string, *tools.PendingWrite, error) {
	if a.deps.Registry == nil {
		return "tool registry not available", nil, fmt.Errorf("tool registry not available")
	}
	tool, ok := a.deps.Registry.Get(tc.Name)
	if !ok {
		return fmt.Sprintf("unknown tool: %s", tc.Name), nil, fmt.Errorf("unknown tool: %s", tc.Name)
	}

	// Parse input JSON into map[string]string
	input := map[string]string{}
	if tc.Input != "" {
		var raw map[string]interface{}
		if err := json.Unmarshal([]byte(tc.Input), &raw); err == nil {
			for k, v := range raw {
				switch val := v.(type) {
				case string:
					input[k] = val
				default:
					input[k] = fmt.Sprintf("%v", val)
				}
			}
		}
	}

	start := time.Now()

	// Bound every tool execution: a hung tool (shell children holding pipes
	// open, an unresponsive MCP server) must degrade to a failed tool result,
	// never stall the agent loop and the UI with it.
	timeout := toolTimeout
	if tc.Name == "sub_agent" {
		timeout = subAgentToolTimeout
	}
	toolCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Tools backed by external sources (MCP) need nested JSON preserved; the
	// flat map conversion above would destroy objects and arrays.
	if raw, ok := tool.(tools.RawInputTool); ok {
		result, err := raw.ExecuteRaw(toolCtx, tc.Input)
		duration := time.Since(start)
		succeeded := err == nil && !result.Failed
		if onTool != nil {
			onTool(ToolCall{Name: tc.Name, Input: tc.Input, Output: result.Output, Duration: duration, Succeeded: succeeded, Pending: result.Pending})
		}
		a.deps.Logger.Infof("tool=%s success=%t duration=%s", tc.Name, succeeded, duration)
		return result.Output, result.Pending, nil
	}

	result, err := tool.Execute(toolCtx, input)
	duration := time.Since(start)

	call := ToolCall{
		Name:      tc.Name,
		Input:     tc.Input,
		Output:    result.Output,
		Duration:  duration,
		Succeeded: !result.Failed && err == nil,
		Pending:   result.Pending,
	}
	// Annotate PendingWrite with the tool_use ID so TUI can update the tool result in state
	if result.Pending != nil {
		result.Pending.ToolUseID = tc.ID
	}
	if onTool != nil {
		onTool(call)
	}
	a.deps.Logger.Infof("tool=%s success=%t duration=%s", tc.Name, call.Succeeded, duration)

	if result.Failed {
		return result.Output, result.Pending, nil
	}
	if err != nil {
		return err.Error(), result.Pending, err
	}
	return result.Output, result.Pending, nil
}
