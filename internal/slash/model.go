package slash

// ModelCommand triggers model selection UI.
type ModelCommand struct{}

func (c *ModelCommand) Name() string        { return "/model" }
func (c *ModelCommand) Usage() string       { return "/model" }
func (c *ModelCommand) Description() string { return "选择模型" }
func (c *ModelCommand) Aliases() []string   { return nil }
func (c *ModelCommand) Match(input string) bool {
	return matchName(input, "/model")
}

func (c *ModelCommand) Handle(input string) Result {
	return Result{Handled: true, Action: ActionShowModelList}
}

func (c *ModelCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *ModelCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
