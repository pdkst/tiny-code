package slash

import (
	"fmt"
	"strings"
)

// AgentCommand handles /agent persona show and switching. The same agent
// definitions pool doubles as the sub_agent subagent_type selection, so the
// listing doubles as the type catalog (Claude Code style).
type AgentCommand struct{}

func (c *AgentCommand) Name() string  { return "/agent" }
func (c *AgentCommand) Usage() string { return "/agent [名称]" }
func (c *AgentCommand) Description() string {
	return "切换主对话人设（列表同时是 sub_agent 可用类型）"
}
func (c *AgentCommand) Aliases() []string { return []string{"/agents"} }
func (c *AgentCommand) Match(input string) bool {
	return matchName(input, "/agent")
}

func (c *AgentCommand) Handle(input string) Result {
	trimmed := strings.TrimSpace(input)
	if trimmed == "/agent" {
		return Result{Handled: true, Action: ActionShowAgents}
	}
	if strings.HasPrefix(trimmed, "/agent ") {
		name := strings.TrimSpace(strings.TrimPrefix(trimmed, "/agent "))
		if name == "" {
			return Result{Handled: true, Action: ActionShowAgents}
		}
		return Result{
			Handled: true,
			Effect: func(ctx EffectContext) Result {
				if err := ctx.SetAgent(name); err != nil {
					return Result{Output: fmt.Sprintf("agent: %v", err)}
				}
				return Result{Output: fmt.Sprintf("agent switched to %s", name)}
			},
		}
	}
	return Result{Handled: true, Action: ActionShowAgents}
}

func (c *AgentCommand) Complete(input string) []Suggestion {
	if strings.TrimSpace(input) == "/agent" {
		return []Suggestion{
			{Value: "/agent", Display: "/agent <名称>", Description: c.Description()},
		}
	}
	return nil
}

func (c *AgentCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	if suggestion.Value == "/agent" {
		return "/agent "
	}
	return suggestion.Value
}
