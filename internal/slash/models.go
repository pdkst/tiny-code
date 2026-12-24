package slash

import "strings"

// ModelsCommand fetches the live model list from the provider /models endpoint.
type ModelsCommand struct{}

func (c *ModelsCommand) Name() string        { return "/models" }
func (c *ModelsCommand) Usage() string       { return "/models [save]" }
func (c *ModelsCommand) Description() string { return "拉取端点可用模型" }
func (c *ModelsCommand) Aliases() []string   { return nil }
func (c *ModelsCommand) Match(input string) bool {
	return matchName(input, "/models")
}

// Handle dispatches on the optional argument: "save" merges the fetched list
// into models.json, no argument opens the live model picker overlay.
func (c *ModelsCommand) Handle(input string) Result {
	arg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input), "/models"))
	if arg == "save" {
		return Result{Handled: true, Action: ActionSaveEndpointModels}
	}
	return Result{Handled: true, Action: ActionShowEndpointModels}
}

func (c *ModelsCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *ModelsCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
