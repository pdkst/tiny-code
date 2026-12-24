package slash

import (
	"fmt"
	"strings"

	"tinycode/internal/memory"
)

// MemoriesCommand manages the agent's persisted fact memories. /memories
// lists entries; /memories open <name> edits one in $EDITOR; /memories
// delete <name> removes it. (The related /memory command covers AGENTS.md
// workspace instructions instead.)
type MemoriesCommand struct{}

func (c *MemoriesCommand) Name() string        { return "/memories" }
func (c *MemoriesCommand) Usage() string       { return "/memories [open|delete <名称>]" }
func (c *MemoriesCommand) Description() string { return "查看/编辑/删除持久化记忆条目" }
func (c *MemoriesCommand) Aliases() []string   { return nil }
func (c *MemoriesCommand) Match(input string) bool {
	return matchName(input, "/memories")
}

func (c *MemoriesCommand) Handle(input string) Result {
	trimmed := strings.TrimSpace(input)
	arg := strings.TrimSpace(strings.TrimPrefix(trimmed, "/memories"))
	sub, name := splitSubcommand(arg)
	switch sub {
	case "":
		return Result{Handled: true, Output: memory.Status(workspaceProvider())}
	case "open", "edit":
		m, ok := memory.Find(workspaceProvider(), name)
		if !ok {
			return Result{Handled: true, Output: c.unknownName(name)}
		}
		return Result{Handled: true, Action: ActionEditMemory, Data: m.Path}
	case "delete", "rm":
		if err := memory.Delete(workspaceProvider(), name); err != nil {
			return Result{Handled: true, Output: err.Error() + "\n" + memory.Status(workspaceProvider())}
		}
		return Result{Handled: true, Output: "已删除记忆 " + name + " — 下一轮系统提示不再包含它"}
	default:
		return Result{Handled: true, Output: fmt.Sprintf("unknown subcommand: %s — use /memories [open|delete <名称>]", sub)}
	}
}

func (c *MemoriesCommand) unknownName(name string) string {
	return fmt.Sprintf("unknown memory: %s\n%s", name, memory.Status(workspaceProvider()))
}

func (c *MemoriesCommand) Complete(input string) []Suggestion {
	trimmed := strings.TrimSpace(input)
	// Exact "/memories" completes to nothing so Enter runs the plain command.
	if trimmed == "/memories" {
		return nil
	}
	if !strings.HasPrefix(trimmed, "/memories ") {
		return nil
	}
	sub, name := splitSubcommand(strings.TrimSpace(strings.TrimPrefix(trimmed, "/memories ")))
	if sub == "" {
		return []Suggestion{
			{Value: "/memories open", Display: "/memories open <名称>", Description: "用 $EDITOR 编辑记忆"},
			{Value: "/memories delete", Display: "/memories delete <名称>", Description: "删除记忆"},
		}
	}
	if (sub == "open" || sub == "edit" || sub == "delete" || sub == "rm") && name == "" {
		var out []Suggestion
		for _, m := range memory.Discover(workspaceProvider()) {
			value := "/memories " + sub + " " + m.Name
			display := "/memories " + sub + " " + m.Name
			if m.Description != "" {
				display += " — " + m.Description
			}
			out = append(out, Suggestion{Value: value, Display: display, Description: "记忆条目"})
		}
		return out
	}
	// Partial subcommand ("o" → open): keep only the subcommands it prefixes.
	if name == "" {
		var out []Suggestion
		for _, cand := range []struct{ full, display, desc string }{
			{"open", "/memories open <名称>", "用 $EDITOR 编辑记忆"},
			{"delete", "/memories delete <名称>", "删除记忆"},
		} {
			if strings.HasPrefix(cand.full, sub) {
				out = append(out, Suggestion{Value: "/memories " + cand.full, Display: cand.display, Description: cand.desc})
			}
		}
		return out
	}
	return nil
}

func (c *MemoriesCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}

// splitSubcommand splits "open name-x" into ("open", "name-x"); a single
// token is treated as the subcommand with no argument.
func splitSubcommand(arg string) (sub, name string) {
	sub, name, _ = strings.Cut(arg, " ")
	return strings.TrimSpace(sub), strings.TrimSpace(name)
}
