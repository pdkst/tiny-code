package slash

// NewCommand creates a new session.
type NewCommand struct{}

func (c *NewCommand) Name() string        { return "/new" }
func (c *NewCommand) Usage() string       { return "/new" }
func (c *NewCommand) Description() string { return "create new session" }

func (c *NewCommand) Handle(input string) Result {
	return Result{Handled: true, Output: "new session created"}
}

func (c *NewCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *NewCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}