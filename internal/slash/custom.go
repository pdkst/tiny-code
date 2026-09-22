package slash

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Custom prompt commands: Claude-Code-style markdown files at
// <workspace>/.litecode/commands/*.md and ~/.litecode/commands/*.md (project
// shadows user on the same name). Frontmatter honors `description`; the body
// is the prompt template with $ARGUMENTS replaced by what the user typed
// after the command name:
//
//	---
//	description: 审查当前 diff 的正确性
//	---
//	请审查以下改动，关注正确性与安全：$ARGUMENTS

// PromptCommand is one user-defined slash command backed by a markdown
// template. Running it submits the rendered prompt through the agent, exactly
// like typing the prompt by hand.
type PromptCommand struct {
	name        string // "/review"
	description string
	template    string
	source      string
}

func (c *PromptCommand) Name() string        { return c.name }
func (c *PromptCommand) Usage() string       { return c.name + " [参数]" }
func (c *PromptCommand) Description() string { return c.description }
func (c *PromptCommand) Aliases() []string   { return nil }
func (c *PromptCommand) Match(input string) bool {
	return matchName(input, c.name)
}

func (c *PromptCommand) Handle(input string) Result {
	args := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input), c.name))
	prompt := c.template
	if args != "" {
		// Substitute the placeholders only when the user supplied text, so a
		// bare command still shows the model where its input belongs.
		prompt = strings.ReplaceAll(prompt, "$ARGUMENTS", args)
		prompt = strings.ReplaceAll(prompt, "$1", args)
	}
	return Result{Handled: true, Action: ActionSubmitPrompt, Data: prompt}
}

func (c *PromptCommand) Complete(input string) []Suggestion {
	if strings.TrimSpace(input) == c.name {
		return []Suggestion{{Value: c.name, Display: c.name + " [参数]", Description: c.description}}
	}
	return nil
}

func (c *PromptCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	if suggestion.Value == c.name {
		return c.name + " "
	}
	return suggestion.Value
}

// LoadCustomCommands discovers custom prompt commands and registers them.
// Built-in commands always win: a custom file shadowing a built-in name is
// skipped. Returns the number of commands registered.
func LoadCustomCommands(workspace string) int {
	byName := map[string]customCommand{}
	for _, scan := range []struct {
		dir    string
		source string
	}{
		{userCommandsDir(), "user"},
		{projectCommandsDir(workspace), "project"},
	} {
		if scan.dir == "" {
			continue
		}
		for _, cmd := range scanCommandsDir(scan.dir, scan.source) {
			byName[cmd.name] = cmd
		}
	}
	count := 0
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if defaultRegistry.RegisterPrompt(&PromptCommand{
			name:        name,
			description: byName[name].description,
			template:    byName[name].template,
			source:      byName[name].source,
		}) {
			count++
		}
	}
	return count
}

type customCommand struct {
	name        string
	description string
	template    string
	source      string
}

func userCommandsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".litecode", "commands")
}

func projectCommandsDir(workspace string) string {
	if workspace == "" {
		return ""
	}
	return filepath.Join(workspace, ".litecode", "commands")
}

func scanCommandsDir(dir, source string) []customCommand {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []customCommand
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		description, template := splitCommandFrontmatter(string(data))
		if strings.TrimSpace(template) == "" {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(entry.Name()), filepath.Ext(entry.Name()))
		out = append(out, customCommand{
			name:        "/" + name,
			description: description,
			template:    template,
			source:      source,
		})
	}
	return out
}

// splitCommandFrontmatter splits the `---` fenced block (only description is
// honored) from the markdown body.
func splitCommandFrontmatter(text string) (description, body string) {
	body = text
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", strings.TrimSpace(body)
	}
	rest := normalized[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", strings.TrimSpace(body)
	}
	block := rest[:end]
	after := strings.TrimPrefix(rest[end+4:], "\n")
	body = strings.TrimSpace(after)
	for _, line := range strings.Split(block, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.TrimSpace(key) == "description" && description == "" {
			description = strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	return description, body
}
