package slash

import (
	"fmt"
	"strings"

	"tiny-code/internal/safety"
)

var modeSuggestions = []Suggestion{
	{Value: "bypass", Display: "/mode bypass", Description: "switch to bypass mode"},
	{Value: "plan", Display: "/mode plan", Description: "switch to plan mode"},
	{Value: "read", Display: "/mode read", Description: "switch to read mode"},
	{Value: "write", Display: "/mode write", Description: "switch to write mode"},
}

// ModeCommand handles /mode selection and switching.
type ModeCommand struct{}

func (c *ModeCommand) Name() string        { return "/mode" }
func (c *ModeCommand) Usage() string       { return "/mode <read|write|plan|bypass>" }
func (c *ModeCommand) Description() string { return "show or switch permission mode" }
func (c *ModeCommand) Aliases() []string   { return nil }

func (c *ModeCommand) Handle(input string) Result {
	trimmed := strings.TrimSpace(input)
	if trimmed == "/mode" || trimmed == "" {
		return Result{Handled: true, Action: ActionShowModes}
	}
	if strings.HasPrefix(trimmed, "/mode ") {
		newMode := strings.TrimSpace(strings.TrimPrefix(trimmed, "/mode "))
		parsed := safety.ParseMode(newMode)
		return Result{
			Handled: true,
			Output:  fmt.Sprintf("mode: %s", parsed),
			Data:    string(parsed),
			Effect: func(ctx EffectContext) Result {
				ctx.SetMode(string(parsed))
				ctx.UpdateStatus()
				return Result{}
			},
		}
	}
	return Result{Handled: true, Action: ActionShowModes}
}

func (c *ModeCommand) Complete(input string) []Suggestion {
	trimmed := strings.TrimSpace(input)
	if trimmed == "/mode" {
		return []Suggestion{
			{Value: "/mode", Display: "/mode <read|write|plan|bypass>", Description: "show or switch permission mode"},
		}
	}
	if !strings.HasPrefix(trimmed, "/mode ") {
		return nil
	}
	prefix := strings.TrimSpace(strings.TrimPrefix(trimmed, "/mode "))
	suggestions := make([]Suggestion, 0, len(modeSuggestions))
	for _, s := range modeSuggestions {
		if prefix == "" || strings.HasPrefix(s.Value, prefix) {
			suggestions = append(suggestions, s)
		}
	}
	return suggestions
}

func (c *ModeCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	trimmed := strings.TrimSpace(input)
	if strings.HasPrefix(trimmed, "/mode") && !strings.HasPrefix(suggestion.Value, "/") {
		return "/mode " + suggestion.Value
	}
	if suggestion.Value == "/mode" {
		return "/mode "
	}
	return suggestion.Value
}
