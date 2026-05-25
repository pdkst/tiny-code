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