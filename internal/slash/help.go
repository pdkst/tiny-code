package slash

import (
	"strings"
)

// HelpCommand shows available slash commands.
type HelpCommand struct{}

func (c *HelpCommand) Name() string        { return "/help" }
func (c *HelpCommand) Usage() string       { return "/help" }
func (c *HelpCommand) Description() string { return "show available slash commands" }
func (c *HelpCommand) Aliases() []string   { return []string{"/h"} }

func (c *HelpCommand) Handle(input string) Result {
	return Result{Handled: true, Output: helpOutput()}
}

func (c *HelpCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *HelpCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}

func helpOutput() string {
	reg := defaultRegistry
	if reg == nil {
		return ""
	}
	defs := reg.Commands()
	parts := make([]string, 0, len(defs))
	for _, def := range defs {
		parts = append(parts, def.Name)
	}
	return strings.Join(parts, " ")
}