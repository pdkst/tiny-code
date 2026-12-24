package slash

import "strings"

// ToolsCommand lists available local tools.
type ToolsCommand struct{}

func (c *ToolsCommand) Name() string        { return "/tools" }
func (c *ToolsCommand) Usage() string       { return "/tools" }
func (c *ToolsCommand) Description() string { return "查看可用工具清单" }
func (c *ToolsCommand) Aliases() []string   { return nil }
func (c *ToolsCommand) Match(input string) bool {
	return matchName(input, "/tools")
}

func (c *ToolsCommand) Handle(input string) Result {
	return Result{Handled: true, Output: strings.TrimSpace(toolsOutput)}
}

// toolsOutput 概览内置工具；动态来源（skill / MCP）指向各自命令查看。
const toolsOutput = `tools:
  文件: list_files read_file write_file edit_file mkdir move delete
  搜索: grep glob
  执行: run_shell (! 前缀手动执行)
  委派: sub_agent (+ task_output 收取后台报告)
  其他: todo_write web_fetch skill memory
  动态: MCP 工具（/mcp 查看）、技能（/skill 查看）、记忆（/memories 查看）`

func (c *ToolsCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *ToolsCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
