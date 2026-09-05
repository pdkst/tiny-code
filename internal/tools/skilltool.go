package tools

import (
	"context"
	"fmt"
	"strings"

	"tiny-code/internal/skill"
)

// SkillTool loads a discovered skill's full instructions into the model's
// context. Its description carries the skill listing so the model can pick
// the right skill without a separate lookup round.
type SkillTool struct {
	Workspace string
	// Skills re-discovers skills on every call so newly added skills are
	// picked up mid-session without a restart.
	Skills func() []skill.Skill
}

func (t *SkillTool) Name() string { return "skill" }

func (t *SkillTool) Description() string {
	var b strings.Builder
	b.WriteString("Load a skill's full instructions to follow them for the current task. Call this BEFORE doing work that matches a skill's description, then apply the returned instructions. Available skills:")
	skills := t.list()
	if len(skills) == 0 {
		b.WriteString(" none")
		return b.String()
	}
	for _, s := range skills {
		b.WriteString("\n- " + s.Name)
		if s.Description != "" {
			b.WriteString(": " + s.Description)
		}
	}
	return b.String()
}

func (t *SkillTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"name": {Type: "string", Description: "Name of the skill to load"},
		},
		Required: []string{"name"},
	}
}

func (t *SkillTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	return t.load(input["name"]), nil
}

func (t *SkillTool) list() []skill.Skill {
	if t.Skills == nil {
		return nil
	}
	return t.Skills()
}

func (t *SkillTool) load(name string) ToolResult {
	name = strings.TrimSpace(name)
	if name == "" {
		return ToolResult{Output: "error: missing skill name", Failed: true}
	}
	s, ok := skill.Find(t.Workspace, name)
	if !ok {
		names := make([]string, 0)
		for _, cand := range t.list() {
			names = append(names, cand.Name)
		}
		return ToolResult{
			Output: fmt.Sprintf("error: unknown skill %q; available skills: %s", name, strings.Join(names, ", ")),
			Failed: true,
		}
	}
	var b strings.Builder
	b.WriteString("# Skill: " + s.Name + "\n")
	if s.Description != "" {
		b.WriteString(s.Description + "\n")
	}
	b.WriteString("\n" + s.Body)
	return ToolResult{Output: strings.TrimRight(b.String(), "\n")}
}
