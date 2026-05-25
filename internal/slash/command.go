package slash

// Action represents a UI action the TUI should perform after a slash command.
type Action int

const (
	ActionNone Action = iota
	ActionShowSessions
	ActionShowModes
	ActionShowModelList
	ActionShowProviders
)

// Result is returned by a Command handler.
type Result struct {
	Handled bool
	Output  string
	Exit    bool
	Action  Action
	Data    string // extra context (e.g. new mode name, new session name)
}

// Suggestion represents a completion suggestion.
type Suggestion struct {
	Value       string
	Display     string
	Description string
}

// CommandDef is a lightweight descriptor for listing available commands.
type CommandDef struct {
	Name        string
	Usage       string
	Description string
}

// Command is the interface each slash command implements.
type Command interface {
	Name() string
	Usage() string
	Description() string
	Handle(input string) Result
	Complete(input string) []Suggestion
	ApplySuggestion(input string, suggestion Suggestion) string
}