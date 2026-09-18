package slash

import (
	"fmt"
	"strings"

	"tiny-code/internal/safety"
)

var modeSuggestions = []Suggestion{
	{Value: "bypass", Display: "/mode bypass", Description: "切换到 bypass 模式（跳过确认）"},
	{Value: "plan", Display: "/mode plan", Description: "切换到 plan 模式（只读规划）"},
	{Value: "read", Display: "/mode read", Description: "切换到 read 模式（默认只读）"},
	{Value: "write", Display: "/mode write", Description: "切换到 write 模式（允许写入）"},
}

// ModeCommand handles /mode selection and switching.
type ModeCommand struct{}

func (c *ModeCommand) Name() string        { return "/mode" }
func (c *ModeCommand) Usage() string       { return "/mode <read|write|plan|bypass>" }
func (c *ModeCommand) Description() string { return "查看或切换权限模式" }
func (c *ModeCommand) Aliases() []string   { return nil }
func (c *ModeCommand) Match(input string) bool {
	return matchName(input, "/mode")
}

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
			{Value: "/mode", Display: "/mode <read|write|plan|bypass>", Description: "查看或切换权限模式"},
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
