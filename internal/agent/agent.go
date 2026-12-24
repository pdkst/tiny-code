package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"tinycode/internal/config"
	"tinycode/internal/llm"
	"tinycode/internal/logger"
	"tinycode/internal/session"
	"tinycode/internal/skill"
	"tinycode/internal/tools"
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
	// AgentDefs returns the live agent pool used to resolve sub_agent's
	// subagent_type (persona, tool whitelist and model per definition). nil or
	// an unknown type falls back to the built-in default sub-agent.
	AgentDefs func() []config.AgentDef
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
	AgentType  string `json:"agentType,omitempty"`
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

// SubAgentEventPrefix exposes the marker for consumers of the emit channel
// (line mode, ACP) that need to recognize and strip sub-agent events.
func SubAgentEventPrefix() string { return subAgentEventPrefix }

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

// Attachments carries extra user inputs that ride along with a prompt:
// clipboard-pasted text blocks (appended verbatim, never scanned for @/$
// mentions) and clipboard-pasted images (loaded from disk into image blocks).
type Attachments struct {
	PastedText string
	Images     []session.ImageAttachment
}

func (a *Agent) Run(ctx context.Context, state *session.State, input string, onTool func(ToolCall), emit func(string) error) error {
	return a.RunWithAttachments(ctx, state, input, Attachments{}, onTool, emit)
}

// RunWithAttachments is Run plus pasted-text/image attachments.
func (a *Agent) RunWithAttachments(ctx context.Context, state *session.State, input string, att Attachments, onTool func(ToolCall), emit func(string) error) error {
	// Backward-compatible: @-prefix / !-prefix manual tool invocations run the
	// tool directly with the raw input; everything else goes through the
	// agentic loop with @file mentions expanded into quoted file content.
	if isManualToolInput(input) {
		state.Append("user", input)
		if handled, err := a.tryTool(ctx, input, onTool, emit); handled || err != nil {
			if err != nil {
				state.Append("assistant", err.Error())
			}
			return err
		}
		return nil
	}

	expanded := a.expandMentions(input)
	expanded = a.expandSkillMentions(input, expanded)
	if strings.TrimSpace(att.PastedText) != "" {
		if strings.TrimSpace(expanded) != "" {
			expanded += "\n\n"
		}
		expanded += strings.TrimSpace(att.PastedText)
	}
	images, notes := loadImageAttachments(state.Workspace, att.Images)
	if len(notes) > 0 {
		if strings.TrimSpace(expanded) != "" {
			expanded += "\n\n"
		}
		expanded += strings.Join(notes, "\n")
	}
	state.AppendWithImages("user", expanded, images)

	return a.runAgenticLoop(ctx, state, onTool, emit)
}

// Image limits keep one message from blowing up the request payload.
const (
	maxImagesPerMessage = 4
	maxImageBytes       = 10 << 20 // 10 MB per image
)

// loadImageAttachments reads image files into base64 content blocks, returning
// the loaded attachments plus inline notes for images that could not be used.
func loadImageAttachments(workspace string, images []session.ImageAttachment) ([]session.ImageAttachment, []string) {
	if len(images) == 0 {
		return nil, nil
	}
	var loaded []session.ImageAttachment
	var notes []string
	for _, img := range images {
		name := img.Name
		if name == "" {
			name = filepath.Base(img.Path)
		}
		if len(loaded) >= maxImagesPerMessage {
			notes = append(notes, "[图片 "+name+" 未附加：单条消息最多 "+fmt.Sprint(maxImagesPerMessage)+" 张图片]")
			continue
		}
		path := img.Path
		if !filepath.IsAbs(path) && workspace != "" {
			path = filepath.Join(workspace, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			notes = append(notes, "[图片 "+name+" 读取失败: "+err.Error()+"]")
			continue
		}
		if len(data) == 0 {
			notes = append(notes, "[图片 "+name+" 为空文件，已跳过]")
			continue
		}
		if len(data) > maxImageBytes {
			notes = append(notes, "[图片 "+name+" 超过 10MB，已跳过]")
			continue
		}
		mediaType := img.MediaType
		if mediaType == "" {
			mediaType = imageMediaType(path)
		}
		loaded = append(loaded, session.ImageAttachment{
			Name:      name,
			MediaType: mediaType,
			Path:      img.Path,
			Data:      base64.StdEncoding.EncodeToString(data),
		})
	}
	return loaded, notes
}

func imageMediaType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return "image/png"
	}
}

// manualToolWords are the @-prefixed direct tool invocations; @ tokens that
// are not one of these are file mentions.
var manualToolWords = map[string]bool{
	"@list": true, "@read": true, "@search": true,
	"@write": true, "@edit": true, "@subagent": true,
}

// isManualToolInput reports whether input is a "!" shell or "@<tool>" direct
// invocation (vs a normal message that may contain @file mentions).
func isManualToolInput(input string) bool {
	trimmed := strings.TrimSpace(input)
	if strings.HasPrefix(trimmed, "!") {
		return true
	}
	head, _, ok := strings.Cut(trimmed, " ")
	if !ok {
		head = trimmed
	}
	return manualToolWords[strings.ToLower(head)]
}

// mentionRe matches @path tokens in normal messages (word/path characters
// only, so "@read" style words and punctuation-adjacent emails don't match).
var mentionRe = regexp.MustCompile(`(?:^|\s)@([\w.\-/]+)`)

// Mention limits keep one message from flooding the context.
const (
	maxMentions     = 8
	maxMentionLines = 400
	maxMentionBytes = 16 << 10
)

// expandMentions replaces @path tokens with quoted file content appended to
// the message (Claude Code mention semantics): the user's text keeps the
// @path markers, and each referenced file rides along below it. Relative
// paths resolve against the workspace root; read failures are noted inline so
// the model knows the reference couldn't be resolved.
func (a *Agent) expandMentions(input string) string {
	if a.deps.Files == nil {
		return input
	}
	matches := mentionRe.FindAllStringSubmatch(input, -1)
	if len(matches) == 0 {
		return input
	}
	var b strings.Builder
	b.WriteString(input)
	seen := map[string]bool{}
	for _, m := range matches {
		path := m[1]
		if manualToolWords[strings.ToLower("@"+path)] || seen[path] {
			continue
		}
		if len(seen) >= maxMentions {
			b.WriteString("\n\n[引用文件过多，仅展开前 " + fmt.Sprint(maxMentions) + " 个]")
			break
		}
		seen[path] = true
		if !filepath.IsAbs(path) && a.deps.Files.Workspace() != "" {
			path = filepath.Join(a.deps.Files.Workspace(), path)
		}
		content, err := a.deps.Files.ReadFile(path)
		if err != nil {
			fmt.Fprintf(&b, "\n\n[引用文件 %s 读取失败: %v]", m[1], err)
			continue
		}
		content = truncateMentionContent(content)
		fmt.Fprintf(&b, "\n\n[引用文件 %s]\n%s\n[/引用文件]", m[1], content)
	}
	return b.String()
}

// skillMentionRe matches $name / ¥name tokens in normal messages (both
// symbols trigger skill references: ¥ is Shift+4 under a Chinese IME).
var skillMentionRe = regexp.MustCompile(`(?:^|\s)[$¥]([\w.\-/]+)`)

// maxSkillMentions caps how many distinct skills one message can pull in.
const maxSkillMentions = 4

// expandSkillMentions appends the instructions of every $skill / ¥skill token
// that names an existing skill to the already-expanded message. Unknown tokens
// (e.g. prices like "$100") are left untouched with no error note.
func (a *Agent) expandSkillMentions(input, base string) string {
	matches := skillMentionRe.FindAllStringSubmatch(input, -1)
	if len(matches) == 0 {
		return base
	}
	workspace := ""
	if a.deps.Files != nil {
		workspace = a.deps.Files.Workspace()
	}
	var b strings.Builder
	b.WriteString(base)
	seen := map[string]bool{}
	for _, m := range matches {
		name := m[1]
		if seen[name] {
			continue
		}
		s, ok := skill.Find(workspace, name)
		if !ok {
			continue // not a skill: treat as literal text (e.g. $100)
		}
		if len(seen) >= maxSkillMentions {
			b.WriteString("\n\n[引用技能过多，仅展开前 " + fmt.Sprint(maxSkillMentions) + " 个]")
			break
		}
		seen[name] = true
		var body strings.Builder
		body.WriteString("# Skill: " + s.Name + "\n")
		if s.Description != "" {
			body.WriteString(s.Description + "\n")
		}
		body.WriteString("\n" + s.Body)
		content := truncateMentionContent(body.String())
		fmt.Fprintf(&b, "\n\n[引用技能 %s]\n%s\n[/引用技能]", s.Name, content)
	}
	return b.String()
}

// truncateMentionContent caps a quoted file at maxMentionLines / maxMentionBytes.
func truncateMentionContent(content string) string {
	content = strings.TrimRight(content, "\n")
	if len(content) > maxMentionBytes {
		content = content[:maxMentionBytes]
		// Snap back to a rune boundary.
		for len(content) > 0 && !utf8.RuneStart(content[len(content)-1]) {
			content = content[:len(content)-1]
		}
		content += "\n… [超长截断]"
	}
	lines := strings.Split(content, "\n")
	if len(lines) > maxMentionLines {
		content = strings.Join(lines[:maxMentionLines], "\n") + fmt.Sprintf("\n… [共 %d 行，仅展开前 %d 行]", len(lines), maxMentionLines)
	}
	return content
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
		a.deps.SubAgent.Delegate = func(taskCtx context.Context, task, agentType string) (string, error) {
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
			return a.runSubAgent(taskCtx, state, task, agentType, false, emitEvent)
		}
		a.deps.SubAgent.StartBackground = func(taskCtx context.Context, task, agentType string) (string, error) {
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
			handle := a.deps.SubAgent.StartTask(id, task, agentType)
			// The dispatching tool call returns at once, so taskCtx is
			// canceled when executeToolCall returns — decouple the background
			// run with its own timeout (interrupting the main run with Esc
			// still cancels everything through the run's parent ctx).
			runCtx, cancel := context.WithTimeout(context.WithoutCancel(taskCtx), subAgentToolTimeout)
			go func() {
				defer cancel()
				summary, err := a.runSubAgent(runCtx, state, task, agentType, true, emitEvent)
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
		if resp != nil {
			state.AddUsage(resp.Usage.InputTokens, resp.Usage.OutputTokens)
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

// subAgentTools is the default read-only toolset for delegated runs: no
// sub-agent recursion, no task_output, no workspace mutations.
func subAgentTools(reg *tools.Registry) *tools.Registry {
	return reg.Without("sub_agent", "task_output", "write_file", "edit_file", "mkdir", "move", "delete")
}

// resolveSubAgentDef looks up agentType in the live agent pool. The built-in
// default ("" or unknown types) has no definition — callers fall back to the
// built-in prompt and read-only toolset.
func (a *Agent) resolveSubAgentDef(agentType string) (config.AgentDef, bool) {
	agentType = strings.TrimSpace(agentType)
	if agentType == "" || a.deps.AgentDefs == nil {
		return config.AgentDef{}, false
	}
	for _, def := range a.deps.AgentDefs() {
		if def.Name == agentType {
			return def, true
		}
	}
	return config.AgentDef{}, false
}

// runSubAgent executes a delegated task in an isolated agent loop: its own
// message history, a read-only toolset (no sub_agent recursion, no writes) and
// a sub-agent system prompt. agentType selects a definition from the agent
// pool (Claude-Code-style): the definition supplies the prompt, optionally a
// tool whitelist (still minus recursion/writes) and optionally an overriding
// model. The final assistant message is returned as the report the parent sees
// as the tool result. When emitEvent is non-nil, the sub-agent's progress
// (thinking, text, tool calls) is streamed out so the TUI can replay it in a
// side pane; background runs are marked in the start event so the TUI keeps
// their pane alive across the dispatching turn.
func (a *Agent) runSubAgent(ctx context.Context, parent *session.State, task, agentType string, background bool, emitEvent func(SubAgentEvent) error) (string, error) {
	if emitEvent != nil {
		_ = emitEvent(SubAgentEvent{Kind: "start", Task: task, AgentType: agentType, Background: background})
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
	prompt := SubAgentSystemPrompt
	model := parent.Model
	registry := subAgentTools(a.deps.Registry)
	def, ok := a.resolveSubAgentDef(agentType)
	if ok {
		if strings.TrimSpace(def.Prompt) != "" {
			prompt = def.Prompt
		}
		if strings.TrimSpace(def.Model) != "" {
			model = strings.TrimSpace(def.Model)
		}
		if len(def.Tools) > 0 {
			// Whitelist wins, but recursion and write tools stay excluded no
			// matter what the definition lists.
			registry = a.deps.Registry.With(def.Tools...).Without("sub_agent", "task_output", "write_file", "edit_file", "mkdir", "move", "delete")
		}
	}
	sub := &Agent{
		deps: Dependencies{
			Client:      a.deps.Client,
			Registry:    registry,
			Logger:      a.deps.Logger,
			MaxTokens:   a.deps.MaxTokens,
			Temperature: a.deps.Temperature,
		},
		systemPrompt: prompt,
	}
	state := session.NewState("read", model, parent.Workspace)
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
		// User message with image attachments: text block + image blocks
		if len(msg.Images) > 0 {
			blocks := make([]llm.ContentBlock, 0, len(msg.Images)+1)
			if msg.Content != "" {
				blocks = append(blocks, llm.ContentBlock{Type: "text", Text: msg.Content})
			}
			for _, img := range msg.Images {
				if img.Data == "" {
					continue
				}
				mediaType := img.MediaType
				if mediaType == "" {
					mediaType = imageMediaType(img.Path)
				}
				blocks = append(blocks, llm.ContentBlock{Type: "image", MediaType: mediaType, Data: img.Data})
			}
			if len(blocks) > 0 {
				result = append(result, llm.Message{Role: msg.Role, Content: blocks})
				continue
			}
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
