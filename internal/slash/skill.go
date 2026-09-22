package slash

import (
	"fmt"
	"strings"
)

// SkillEntry is one skill as shown by /skill, decoupled from the skill package.
type SkillEntry struct {
	Name        string
	Description string
	Source      string // "project" or "user"
	Path        string
}

// SkillProvider returns the currently available skills.
type SkillProvider func() []SkillEntry

// SkillCommand handles /skill: list skills, or show one in detail.
type SkillCommand struct {
	Provider SkillProvider
}

func (c *SkillCommand) Name() string        { return "/skill" }
func (c *SkillCommand) Usage() string       { return "/skill [名称]" }
func (c *SkillCommand) Description() string { return "查看技能列表或单个技能详情" }
func (c *SkillCommand) Aliases() []string   { return nil }
func (c *SkillCommand) Match(input string) bool {
	return matchName(input, "/skill")
}

func (c *SkillCommand) Handle(input string) Result {
	trimmed := strings.TrimSpace(input)
	arg := strings.TrimSpace(strings.TrimPrefix(trimmed, "/skill"))
	if c.Provider == nil {
		return Result{Handled: true, Output: "skill provider not configured"}
	}
	skills := c.Provider()
	if arg == "" {
		return Result{Handled: true, Output: formatSkillList(skills)}
	}
	for _, s := range skills {
		if s.Name == arg {
			return Result{Handled: true, Output: formatSkillDetail(s)}
		}
	}
	return Result{Handled: true, Output: fmt.Sprintf("unknown skill: %s\n%s", arg, formatSkillList(skills))}
}

func formatSkillList(skills []SkillEntry) string {
	if len(skills) == 0 {
		return "no skills found — add SKILL.md under .litecode/skills/<name>/ (project) or ~/.litecode/skills/<name>/ (user)"
	}
	lines := make([]string, 0, len(skills)+1)
	lines = append(lines, "skills:")
	for _, s := range skills {
		line := "- " + s.Name
		if s.Description != "" {
			line += " — " + s.Description
		}
		line += " [" + s.Source + "]"
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func formatSkillDetail(s SkillEntry) string {
	var b strings.Builder
	b.WriteString("skill: " + s.Name + " [" + s.Source + "]\n")
	b.WriteString("path: " + s.Path + "\n")
	if s.Description != "" {
		b.WriteString("description: " + s.Description + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (c *SkillCommand) Complete(input string) []Suggestion {
	trimmed := strings.TrimSpace(input)
	if trimmed != "/skill" {
		return nil
	}
	return []Suggestion{
		{Value: "/skill", Display: "/skill [名称]", Description: c.Description()},
	}
}

func (c *SkillCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	if suggestion.Value == "/skill" {
		return "/skill "
	}
	return suggestion.Value
}
