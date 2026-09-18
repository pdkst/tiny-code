package slash

// SessionCommand triggers session list UI (also handles /history, /resume and
// /sessions aliases).
type SessionCommand struct{}

func (c *SessionCommand) Name() string        { return "/session" }
func (c *SessionCommand) Usage() string       { return "/session" }
func (c *SessionCommand) Description() string { return "查看并切换历史会话" }
func (c *SessionCommand) Aliases() []string   { return []string{"/history", "/resume", "/sessions"} }
func (c *SessionCommand) Match(input string) bool {
	return matchName(input, "/session")
}

func (c *SessionCommand) Handle(input string) Result {
	return Result{Handled: true, Action: ActionShowSessions}
}

func (c *SessionCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *SessionCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
