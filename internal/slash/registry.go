package slash

import (
	"sort"
	"strings"
)

// Registry collects and dispatches slash commands.
type Registry struct {
	commands map[string]Command
	aliases  map[string]string // alias → canonical name
}

// NewRegistry creates a registry with all built-in commands registered.
func NewRegistry() *Registry {
	r := &Registry{
		commands: map[string]Command{},
		aliases:  map[string]string{},
	}
	r.Register(&HelpCommand{})
	r.Register(&ClearCommand{})
	r.Register(&ExitCommand{})
	r.Register(&ModeCommand{})
	r.Register(&ModelCommand{})
	r.Register(&ProviderCommand{})
	r.Register(&SessionCommand{})
	r.Register(&NewCommand{})
	r.Register(&RenameCommand{})
	r.Register(&ToolsCommand{})
	r.Register(&AgentCommand{})
	r.Register(&SkillCommand{})
	r.Register(&MCPCommand{})
	r.Register(&MouseCommand{})
	r.Register(&InitCommand{})
	r.Register(&CompactCommand{})
	r.Register(&MemoryCommand{})
	return r
}

// Register adds a command and its aliases to the registry.
func (r *Registry) Register(cmd Command) {
	name := cmd.Name()
	r.commands[name] = cmd
	// Register command-defined aliases
	for _, alias := range cmd.Aliases() {
		r.aliases[alias] = name
	}
}

// resolve returns the canonical command for a name, checking aliases.
func (r *Registry) resolve(name string) Command {
	if cmd, ok := r.commands[name]; ok {
		return cmd
	}
	if alias, ok := r.aliases[name]; ok {
		return r.commands[alias]
	}
	return nil
}

// Handle dispatches input to the appropriate command.
func (r *Registry) Handle(input string) Result {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "/") {
		return Result{}
	}
	cmd := r.resolve(trimmed)
	if cmd != nil {
		return cmd.Handle(trimmed)
	}
	// Try prefix match for /mode <arg>, /rename <arg>, /agent <arg>,
	// /skill <name>, /mcp <subcommand>, /memory [open]
	for prefix, name := range map[string]string{
		"/mode ":   "/mode",
		"/rename ": "/rename",
		"/agent ":  "/agent",
		"/skill ":  "/skill",
		"/mcp ":    "/mcp",
		"/memory ": "/memory",
	} {
		if strings.HasPrefix(trimmed, prefix) {
			return r.commands[name].Handle(trimmed)
		}
	}
	return Result{Handled: true, Output: "unknown command: " + trimmed}
}

// CompletePublic returns suggestions for the given input.
func (r *Registry) CompletePublic(input string) []Suggestion {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "/") {
		return nil
	}
	// Check /mode and /memory sub-completions
	for prefix, name := range map[string]string{"/mode": "/mode", "/memory": "/memory"} {
		if strings.HasPrefix(trimmed, prefix) {
			if cmd := r.resolve(name); cmd != nil {
				suggestions := cmd.Complete(trimmed)
				if len(suggestions) > 0 {
					return suggestions
				}
			}
		}
	}
	return r.completeCommandSuggestions(trimmed)
}

// Commands returns all registered command definitions.
func (r *Registry) Commands() []CommandDef {
	defs := make([]CommandDef, 0, len(r.commands)+len(r.aliases))
	for _, cmd := range r.commands {
		defs = append(defs, CommandDef{
			Name:        cmd.Name(),
			Usage:       cmd.Usage(),
			Description: cmd.Description(),
		})
	}
	// Add aliases as separate defs
	for alias, canonical := range r.aliases {
		if cmd, ok := r.commands[canonical]; ok {
			defs = append(defs, CommandDef{
				Name:        alias,
				Usage:       alias,
				Description: cmd.Description(),
			})
		}
	}
	return defs
}

// ApplySuggestion applies a suggestion to the current input.
func (r *Registry) ApplySuggestion(input string, suggestion Suggestion) string {
	trimmed := strings.TrimSpace(input)
	// Delegate to the command's ApplySuggestion when input starts with the command prefix
	if strings.HasPrefix(trimmed, "/mode") {
		if cmd := r.resolve("/mode"); cmd != nil {
			return cmd.ApplySuggestion(trimmed, suggestion)
		}
	}
	// If suggestion is an alias, find the canonical command name
	canonical := suggestion.Value
	if aliasTarget, ok := r.aliases[suggestion.Value]; ok {
		canonical = aliasTarget
	}
	// Commands that take arguments need a trailing space after the name
	if cmd, ok := r.commands[canonical]; ok && strings.Contains(cmd.Usage(), "<") {
		return canonical + " "
	}
	return canonical
}

func (r *Registry) completeCommandSuggestions(input string) []Suggestion {
	prefix := strings.TrimPrefix(input, "/")
	suggestions := make([]Suggestion, 0)
	// Collect main commands
	for _, cmd := range r.commands {
		name := strings.TrimPrefix(cmd.Name(), "/")
		if prefix == "" || strings.HasPrefix(name, prefix) {
			suggestions = append(suggestions, Suggestion{
				Value:       cmd.Name(),
				Display:     cmd.Usage(),
				Description: cmd.Description(),
			})
		}
	}
	// Collect aliases
	for alias, canonical := range r.aliases {
		aliasPrefix := strings.TrimPrefix(alias, "/")
		if prefix == "" || strings.HasPrefix(aliasPrefix, prefix) {
			if cmd, ok := r.commands[canonical]; ok {
				suggestions = append(suggestions, Suggestion{
					Value:       alias,
					Display:     alias,
					Description: cmd.Description(),
				})
			}
		}
	}
	// Sort alphabetically
	sort.Slice(suggestions, func(i, j int) bool {
		return suggestions[i].Value < suggestions[j].Value
	})
	return suggestions
}
