package slash

// SessionCommand triggers session list UI (also handles /history and /resume aliases).
type SessionCommand struct{}

func (c *SessionCommand) Name() string        { return "/session" }
func (c *SessionCommand) Usage() string       { return "/session" }
func (c *SessionCommand) Description() string { return "show and switch sessions" }
func (c *SessionCommand) Aliases() []string   { return []string{"/history", "/resume"} }

func (c *SessionCommand) Handle(input string) Result {
	return Result{Handled: true, Action: ActionShowSessions}
}

func (c *SessionCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *SessionCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}