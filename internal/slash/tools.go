package slash

// ToolsCommand lists available local tools.
type ToolsCommand struct{}

func (c *ToolsCommand) Name() string        { return "/tools" }
func (c *ToolsCommand) Usage() string       { return "/tools" }
func (c *ToolsCommand) Description() string { return "list local tools" }
func (c *ToolsCommand) Aliases() []string   { return nil }

func (c *ToolsCommand) Handle(input string) Result {
	return Result{Handled: true, Output: "tools: read_file write_file edit_file list_files grep glob mkdir move delete run_shell sub_agent todo_write web_fetch (skills: /skill, MCP tools: /mcp)"}
}

func (c *ToolsCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *ToolsCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
