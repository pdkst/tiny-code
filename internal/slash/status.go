package slash

import (
	"fmt"
	"strings"
)

// RuntimeInfo is the live runtime snapshot rendered by /status, /context and
// /cost, wired at bootstrap from the runtime's config, session state, todo
// store and MCP manager.
type RuntimeInfo struct {
	Provider   string
	Model      string
	Agent      string
	Mode       string
	Workspace  string
	Messages   int
	TokensIn   int
	TokensOut  int
	Requests   int
	TodoDone   int
	TodoTotal  int
	Skills     int
	MCPTotal   int
	MCPHealthy int
}

var runtimeInfoProvider func() RuntimeInfo

// SetRuntimeInfoProvider attaches the live runtime snapshot used by /status,
// /context and /cost. Call once at bootstrap; passing nil leaves the commands
// unconfigured.
func SetRuntimeInfoProvider(fn func() RuntimeInfo) { runtimeInfoProvider = fn }

func runtimeInfo() (RuntimeInfo, bool) {
	if runtimeInfoProvider == nil {
		return RuntimeInfo{}, false
	}
	return runtimeInfoProvider(), true
}

func humanTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// StatusCommand renders the runtime overview.
type StatusCommand struct{}

func (c *StatusCommand) Name() string  { return "/status" }
func (c *StatusCommand) Usage() string { return "/status" }
func (c *StatusCommand) Description() string {
	return "查看运行状态（Provider/模型/人设/用量/MCP）"
}
func (c *StatusCommand) Aliases() []string { return nil }
func (c *StatusCommand) Match(input string) bool {
	return matchName(input, "/status")
}

func (c *StatusCommand) Handle(input string) Result {
	info, ok := runtimeInfo()
	if !ok {
		return Result{Handled: true, Output: "status provider not configured"}
	}
	var b strings.Builder
	b.WriteString("status:\n")
	fmt.Fprintf(&b, "  provider: %s\n", info.Provider)
	fmt.Fprintf(&b, "  model: %s\n", info.Model)
	fmt.Fprintf(&b, "  agent: %s\n", info.Agent)
	fmt.Fprintf(&b, "  mode: %s\n", info.Mode)
	fmt.Fprintf(&b, "  workspace: %s\n", info.Workspace)
	fmt.Fprintf(&b, "  session: %d 条消息 · ↑%s ↓%s tokens · %d 次请求\n",
		info.Messages, humanTokens(info.TokensIn), humanTokens(info.TokensOut), info.Requests)
	if info.TodoTotal > 0 {
		fmt.Fprintf(&b, "  todos: %d/%d 已完成\n", info.TodoDone, info.TodoTotal)
	}
	fmt.Fprintf(&b, "  skills: %d\n", info.Skills)
	if info.MCPTotal > 0 {
		fmt.Fprintf(&b, "  mcp: %d/%d 已连接\n", info.MCPHealthy, info.MCPTotal)
	} else {
		b.WriteString("  mcp: 未配置\n")
	}
	return Result{Handled: true, Output: strings.TrimRight(b.String(), "\n")}
}

func (c *StatusCommand) Complete(input string) []Suggestion { return nil }
func (c *StatusCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}

// ContextCommand shows context-window related counters.
type ContextCommand struct{}

func (c *ContextCommand) Name() string  { return "/context" }
func (c *ContextCommand) Usage() string { return "/context" }
func (c *ContextCommand) Description() string {
	return "查看上下文用量（消息数与 token 累计）"
}
func (c *ContextCommand) Aliases() []string { return nil }
func (c *ContextCommand) Match(input string) bool {
	return matchName(input, "/context")
}

func (c *ContextCommand) Handle(input string) Result {
	info, ok := runtimeInfo()
	if !ok {
		return Result{Handled: true, Output: "status provider not configured"}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "context:\n  messages: %d\n  tokens: ↑%s ↓%s（本会话累计，%d 次请求）\n",
		info.Messages, humanTokens(info.TokensIn), humanTokens(info.TokensOut), info.Requests)
	b.WriteString("  提示：/compact 可把历史压缩为摘要释放上下文")
	return Result{Handled: true, Output: b.String()}
}

func (c *ContextCommand) Complete(input string) []Suggestion { return nil }
func (c *ContextCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}

// CostCommand shows cumulative token usage (no pricing table: tokens only).
type CostCommand struct{}

func (c *CostCommand) Name() string        { return "/cost" }
func (c *CostCommand) Usage() string       { return "/cost" }
func (c *CostCommand) Description() string { return "查看本会话 token 用量统计" }
func (c *CostCommand) Aliases() []string   { return []string{"/usage"} }
func (c *CostCommand) Match(input string) bool {
	return matchName(input, "/cost")
}

func (c *CostCommand) Handle(input string) Result {
	info, ok := runtimeInfo()
	if !ok {
		return Result{Handled: true, Output: "status provider not configured"}
	}
	if info.Requests == 0 {
		return Result{Handled: true, Output: "本会话还没有 token 用量记录（当前 provider 未上报或尚未发起请求）"}
	}
	return Result{Handled: true, Output: fmt.Sprintf(
		"cost: ↑%s 输入 · ↓%s 输出 · %d 次请求（仅统计 token，不计费）",
		humanTokens(info.TokensIn), humanTokens(info.TokensOut), info.Requests)}
}

func (c *CostCommand) Complete(input string) []Suggestion { return nil }
func (c *CostCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
