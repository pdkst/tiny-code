package slash

// CompactCommand asks the host to summarize and truncate the conversation.
type CompactCommand struct{}

func (c *CompactCommand) Name() string        { return "/compact" }
func (c *CompactCommand) Usage() string       { return "/compact" }
func (c *CompactCommand) Description() string { return "压缩会话上下文为摘要" }
func (c *CompactCommand) Aliases() []string   { return nil }
func (c *CompactCommand) Match(input string) bool {
	return matchName(input, "/compact")
}

func (c *CompactCommand) Handle(input string) Result {
	return Result{Handled: true, Action: ActionCompact}
}

func (c *CompactCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *CompactCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
