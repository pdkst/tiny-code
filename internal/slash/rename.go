package slash

import (
	"fmt"
	"strings"
)

// RenameCommand renames the current session.
type RenameCommand struct{}

func (c *RenameCommand) Name() string        { return "/rename" }
func (c *RenameCommand) Usage() string       { return "/rename <名称>" }
func (c *RenameCommand) Description() string { return "重命名当前会话" }
func (c *RenameCommand) Aliases() []string   { return nil }
func (c *RenameCommand) Match(input string) bool {
	return matchName(input, "/rename")
}

func (c *RenameCommand) Handle(input string) Result {
	trimmed := strings.TrimSpace(input)
	if strings.HasPrefix(trimmed, "/rename ") {
		newName := strings.TrimSpace(strings.TrimPrefix(trimmed, "/rename "))
		return Result{
			Handled: true,
			Output:  fmt.Sprintf("renamed to: %s", newName),
			Data:    newName,
			Effect: func(ctx EffectContext) Result {
				_ = ctx.RenameSession(newName)
				ctx.UpdateStatus()
				return Result{}
			},
		}
	}
	return Result{Handled: true, Output: "usage: /rename <名称>"}
}

func (c *RenameCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *RenameCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
