package slash

// ProviderCommand triggers the multi-step provider configuration UI.
type ProviderCommand struct{}

func (c *ProviderCommand) Name() string        { return "/provider" }
func (c *ProviderCommand) Usage() string       { return "/provider" }
func (c *ProviderCommand) Description() string { return "配置 Provider（API 密钥与地址）" }
func (c *ProviderCommand) Aliases() []string   { return nil }
func (c *ProviderCommand) Match(input string) bool {
	return matchName(input, "/provider")
}

func (c *ProviderCommand) Handle(input string) Result {
	return Result{Handled: true, Action: ActionShowProviders}
}

func (c *ProviderCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *ProviderCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
