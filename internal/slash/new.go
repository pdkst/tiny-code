package slash

// NewCommand creates a new session.
type NewCommand struct{}

func (c *NewCommand) Name() string        { return "/new" }
func (c *NewCommand) Usage() string       { return "/new" }
func (c *NewCommand) Description() string { return "新建会话" }
func (c *NewCommand) Aliases() []string   { return []string{"/reset"} }
func (c *NewCommand) Match(input string) bool {
	return matchName(input, "/new")
}

func (c *NewCommand) Handle(input string) Result {
	return Result{
		Handled: true,
		Output:  "new session created",
		Effect: func(ctx EffectContext) Result {
			if err := ctx.NewSession(ctx.Mode(), ctx.Model(), ctx.Workspace()); err != nil {
				return Result{Output: "error: " + err.Error()}
			}
			ctx.CloseSlashCompletion()
			ctx.SetInput("")
			return Result{}
		},
	}
}

func (c *NewCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *NewCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
