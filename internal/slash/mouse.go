package slash

// MouseCommand toggles mouse capture. While mouse capture is on, the TUI
// receives clicks/wheel (tool card toggles, sub-agent panes, wheel scrolling)
// but the terminal's native text selection is taken over. Turning it off
// restores native select/copy; scrolling stays available via ↑/↓ and PgUp/PgDn.
type MouseCommand struct{}

func (c *MouseCommand) Name() string  { return "/mouse" }
func (c *MouseCommand) Usage() string { return "/mouse" }
func (c *MouseCommand) Description() string {
	return "切换鼠标捕获（关闭后恢复原生选中复制）"
}
func (c *MouseCommand) Aliases() []string { return nil }
func (c *MouseCommand) Match(input string) bool {
	return matchName(input, "/mouse")
}

func (c *MouseCommand) Handle(input string) Result {
	return Result{Handled: true, Action: ActionToggleMouse}
}

func (c *MouseCommand) Complete(input string) []Suggestion {
	return []Suggestion{{
		Value:       "/mouse",
		Display:     "/mouse",
		Description: c.Description(),
	}}
}

func (c *MouseCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
