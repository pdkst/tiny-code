package slash

// ExitCommand exits tiny-code.
type ExitCommand struct{}

func (c *ExitCommand) Name() string        { return "/exit" }
func (c *ExitCommand) Usage() string       { return "/exit" }
func (c *ExitCommand) Description() string { return "退出 tiny-code" }
func (c *ExitCommand) Aliases() []string   { return []string{"/q", "/quit"} }
func (c *ExitCommand) Match(input string) bool {
	return matchName(input, "/exit")
}

func (c *ExitCommand) Handle(input string) Result {
	return Result{Handled: true, Output: "bye", Exit: true}
}

func (c *ExitCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *ExitCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
