package slash

import (
	"sort"
	"strings"
)

// Registry collects and dispatches slash commands.
type Registry struct {
	commands map[string]Command
	aliases  map[string]string // alias → canonical name
	order    []string          // registration order for deterministic matching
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
	r.Register(&ModelsCommand{})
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
	r.Register(&MemoriesCommand{})
	r.Register(&TodosCommand{})
	r.Register(&StatusCommand{})
	r.Register(&ContextCommand{})
	r.Register(&CostCommand{})
	r.Register(&ExportCommand{})
	r.Register(&CopyCommand{})
	return r
}

// Register adds a command and its aliases to the registry.
func (r *Registry) Register(cmd Command) {
	name := cmd.Name()
	if _, exists := r.commands[name]; !exists {
		r.order = append(r.order, name)
	}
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

// match finds the command whose Match accepts the input: exact alias match
// first, then each registered command's own Match in registration order.
func (r *Registry) match(input string) Command {
	if alias, ok := r.aliases[input]; ok {
		return r.commands[alias]
	}
	for _, name := range r.order {
		if cmd := r.commands[name]; cmd.Match(input) {
			return cmd
		}
	}
	// Aliases with arguments (e.g. "/history extra") fall back to canonical.
	if i := strings.IndexByte(input, ' '); i > 0 {
		if alias, ok := r.aliases[input[:i]]; ok {
			return r.commands[alias]
		}
	}
	return nil
}

// Handle dispatches input to the appropriate command.
func (r *Registry) Handle(input string) Result {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "/") {
		return Result{}
	}
	if cmd := r.match(trimmed); cmd != nil {
		return cmd.Handle(trimmed)
	}
	return Result{Handled: true, Output: "unknown command: " + trimmed}
}

// CompletePublic returns suggestions for the given input.
func (r *Registry) CompletePublic(input string) []Suggestion {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "/") {
		return nil
	}
	// The command owning this input completes its own arguments first
	// (/mode w, /memory o, /skill n…).
	if cmd := r.match(trimmed); cmd != nil {
		if suggestions := cmd.Complete(trimmed); len(suggestions) > 0 {
			return suggestions
		}
	}
	return r.completeCommandSuggestions(trimmed)
}

// lookupDef returns the CommandDef for a canonical command name (/help uses
// it to render the grouped listing).
func (r *Registry) lookupDef(name string) (CommandDef, bool) {
	cmd, ok := r.commands[name]
	if !ok {
		return CommandDef{}, false
	}
	return CommandDef{Name: cmd.Name(), Usage: cmd.Usage(), Description: cmd.Description()}, true
}

// RegisterPrompt adds a custom prompt command unless a command (or alias)
// with the same name already exists — built-ins always win. Reports whether
// the command was registered.
func (r *Registry) RegisterPrompt(cmd Command) bool {
	if _, exists := r.commands[cmd.Name()]; exists {
		return false
	}
	if _, exists := r.aliases[cmd.Name()]; exists {
		return false
	}
	r.Register(cmd)
	return true
}

// Commands returns all registered command definitions (main names first, then
// aliases pointing at their canonical command).
func (r *Registry) Commands() []CommandDef {
	defs := make([]CommandDef, 0, len(r.commands)+len(r.aliases))
	for _, name := range r.order {
		cmd := r.commands[name]
		defs = append(defs, CommandDef{
			Name:        cmd.Name(),
			Usage:       cmd.Usage(),
			Description: cmd.Description(),
		})
	}
	aliases := make([]string, 0, len(r.aliases))
	for alias := range r.aliases {
		aliases = append(aliases, alias)
	}
	sort.Strings(aliases)
	for _, alias := range aliases {
		if cmd, ok := r.commands[r.aliases[alias]]; ok {
			defs = append(defs, CommandDef{
				Name:        alias,
				Usage:       alias,
				Description: cmd.Description(),
			})
		}
	}
	return defs
}

// commandTakesArgs reports whether a command accepts arguments based on its
// Usage string (e.g. "/mode <…>" or "/models [save]"). Built-ins without any
// argument part have a single-token usage.
func commandTakesArgs(cmd Command) bool {
	if cmd == nil {
		return false
	}
	usage := strings.TrimSpace(cmd.Usage())
	if usage == "" {
		return false
	}
	fields := strings.Fields(usage)
	return len(fields) > 1
}

// TakesArgs reports whether the named slash command (or alias) accepts
// arguments. Commands that take none can be executed immediately from the
// completion popup instead of only filling the input box first.
func (r *Registry) TakesArgs(name string) bool {
	cmd := r.resolve(strings.TrimSpace(name))
	if cmd == nil {
		return false
	}
	return commandTakesArgs(cmd)
}

// ApplySuggestion applies a suggestion to the current input.
func (r *Registry) ApplySuggestion(input string, suggestion Suggestion) string {
	trimmed := strings.TrimSpace(input)
	// Argument-level suggestions (e.g. "write" for /mode) are applied by the
	// command that owns the input.
	if !strings.HasPrefix(suggestion.Value, "/") {
		if cmd := r.match(trimmed); cmd != nil {
			return cmd.ApplySuggestion(trimmed, suggestion)
		}
		return suggestion.Value
	}
	// If suggestion is an alias, find the canonical command name
	canonical := suggestion.Value
	if aliasTarget, ok := r.aliases[suggestion.Value]; ok {
		canonical = aliasTarget
	}
	// Commands that take arguments (required or optional) need a trailing
	// space after the name so the user can keep typing the argument.
	if cmd, ok := r.commands[canonical]; ok && commandTakesArgs(cmd) {
		return canonical + " "
	}
	return canonical
}

func (r *Registry) completeCommandSuggestions(input string) []Suggestion {
	prefix := strings.TrimPrefix(input, "/")
	suggestions := make([]Suggestion, 0)
	// Main commands, in registration order (registry output is sorted below).
	for _, name := range r.order {
		cmd := r.commands[name]
		if prefix == "" || strings.HasPrefix(strings.TrimPrefix(name, "/"), prefix) {
			suggestions = append(suggestions, Suggestion{
				Value:       cmd.Name(),
				Display:     cmd.Usage(),
				Description: cmd.Description(),
			})
		}
	}
	// Aliases come after main names; they stay discoverable without crowding
	// the top of the list.
	for alias, canonical := range r.aliases {
		if prefix == "" || strings.HasPrefix(strings.TrimPrefix(alias, "/"), prefix) {
			if cmd, ok := r.commands[canonical]; ok {
				suggestions = append(suggestions, Suggestion{
					Value:       alias,
					Display:     alias,
					Description: cmd.Description(),
				})
			}
		}
	}
	sort.Slice(suggestions, func(i, j int) bool {
		return suggestions[i].Value < suggestions[j].Value
	})
	return suggestions
}
