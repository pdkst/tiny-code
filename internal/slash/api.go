package slash

// defaultRegistry is the global registry instance used by the public API.
var defaultRegistry = NewRegistry()

// Handle processes a slash command input (public API).
func Handle(input string, mode string) Result {
	return defaultRegistry.Handle(input)
}

// Complete returns suggestions for the given input (public API).
func Complete(input string) []Suggestion {
	return defaultRegistry.CompletePublic(input)
}

// Commands returns all available command definitions (public API).
func Commands() []CommandDef {
	return defaultRegistry.Commands()
}

// ApplySuggestion applies a suggestion to the input (public API).
func ApplySuggestion(input string, suggestion Suggestion) string {
	return defaultRegistry.ApplySuggestion(input, suggestion)
}

// TakesArgs reports whether the named slash command accepts arguments.
func TakesArgs(name string) bool {
	return defaultRegistry.TakesArgs(name)
}

// SetSkillProvider attaches the live skill listing to the /skill command.
// Call once at bootstrap; passing nil leaves the command unconfigured.
func SetSkillProvider(p SkillProvider) {
	if cmd, ok := defaultRegistry.commands["/skill"].(*SkillCommand); ok {
		cmd.Provider = p
	}
}

// SetMCPProvider attaches the MCP runtime state to the /mcp command.
func SetMCPProvider(p MCPProvider) {
	if cmd, ok := defaultRegistry.commands["/mcp"].(*MCPCommand); ok {
		cmd.Provider = p
	}
}

// workspaceProvider returns the current workspace root for commands that need
// filesystem context in Handle (which runs before any EffectContext exists).
var workspaceProvider = func() string { return "" }

// SetWorkspaceProvider wires the workspace-root accessor used by /memory.
func SetWorkspaceProvider(fn func() string) {
	if fn != nil {
		workspaceProvider = fn
	}
}
