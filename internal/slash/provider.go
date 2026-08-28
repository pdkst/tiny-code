package slash

// ProviderCommand triggers the multi-step provider configuration UI.
type ProviderCommand struct{}

func (c *ProviderCommand) Name() string        { return "/provider" }
func (c *ProviderCommand) Usage() string       { return "/provider" }
func (c *ProviderCommand) Description() string { return "configure provider (key and URL)" }
func (c *ProviderCommand) Aliases() []string   { return nil }

func (c *ProviderCommand) Handle(input string) Result {
	return Result{Handled: true, Action: ActionShowProviders}
}

func (c *ProviderCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *ProviderCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}