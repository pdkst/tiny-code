package slash

import (
	"fmt"
	"strings"
)

// TodoEntry is one task-list row as shown by /todos, decoupled from tools.
type TodoEntry struct {
	Content string
	Status  string // pending | in_progress | completed
}

// TodoProvider returns the current session task list.
type TodoProvider func() []TodoEntry

// todoProvider is the live task-list accessor wired at bootstrap.
var todoProvider TodoProvider

// SetTodosProvider attaches the session task list to /todos. Call once at
// bootstrap; passing nil leaves the command unconfigured.
func SetTodosProvider(p TodoProvider) { todoProvider = p }

// TodosCommand shows the session task list maintained via todo_write.
type TodosCommand struct{}

func (c *TodosCommand) Name() string        { return "/todos" }
func (c *TodosCommand) Usage() string       { return "/todos" }
func (c *TodosCommand) Description() string { return "查看会话任务清单（Ctrl+T 同）" }
func (c *TodosCommand) Aliases() []string   { return nil }
func (c *TodosCommand) Match(input string) bool {
	return matchName(input, "/todos")
}

func (c *TodosCommand) Handle(input string) Result {
	if todoProvider != nil {
		return Result{Handled: true, Action: ActionShowTodos, Data: formatTodosList(todoProvider())}
	}
	return Result{Handled: true, Action: ActionShowTodos}
}

// formatTodosList renders the list for line mode /todos.
func formatTodosList(items []TodoEntry) string {
	if len(items) == 0 {
		return "任务清单为空 — 模型会通过 todo_write 维护多步任务清单"
	}
	done := 0
	lines := make([]string, 0, len(items)+1)
	for _, it := range items {
		mark := "[ ]"
		switch it.Status {
		case "in_progress":
			mark = "[~]"
		case "completed":
			mark, done = "[x]", done+1
		}
		lines = append(lines, mark+" "+it.Content)
	}
	lines = append(lines, strings.Repeat("─", 20)+fmt.Sprintf(" %d/%d 已完成", done, len(items)))
	return strings.Join(lines, "\n")
}

func (c *TodosCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *TodosCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
