package slash

// ClearCommand clears the current session content.
type ClearCommand struct{}

func (c *ClearCommand) Name() string        { return "/clear" }
func (c *ClearCommand) Usage() string       { return "/clear" }
func (c *ClearCommand) Description() string { return "清空当前会话内容" }
func (c *ClearCommand) Aliases() []string   { return nil }
func (c *ClearCommand) Match(input string) bool {
	return matchName(input, "/clear")
}

func (c *ClearCommand) Handle(input string) Result {
	return Result{
		Handled: true,
		Output:  "session cleared",
		Effect: func(ctx EffectContext) Result {
			_ = ctx.ClearSession()
			ctx.RefreshView()
			ctx.CloseSlashCompletion()
			ctx.SetInput("")
			return Result{}
		},
	}
}

func (c *ClearCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *ClearCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
