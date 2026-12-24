package slash

import "strings"

// Action represents a UI action the TUI should perform after a slash command.
type Action int

const (
	ActionNone Action = iota
	ActionShowSessions
	ActionShowModes
	ActionShowModelList
	ActionShowProviders
	ActionShowAgents
	ActionToggleMouse
	// ActionSubmitPrompt makes the host run Result.Data through the agent as
	// if the user had typed it (/init).
	ActionSubmitPrompt
	// ActionCompact makes the host summarize and truncate the conversation
	// via Runner.Compact (/compact).
	ActionCompact
	// ActionEditMemory makes the TUI open Result.Data in $EDITOR
	// (/memory open); line mode ignores it.
	ActionEditMemory
	// ActionShowTodos opens the session task list (/todos): the TUI shows the
	// overlay, line mode prints the formatted list.
	ActionShowTodos
	// ActionExportSession writes the current session transcript to
	// Result.Data (a file path) as Markdown (/export).
	ActionExportSession
	// ActionCopyLastReply copies the latest assistant reply to the system
	// clipboard (/copy).
	ActionCopyLastReply
	// ActionShowEndpointModels makes the TUI fetch the provider /models
	// endpoint and open the live model picker overlay (/models).
	ActionShowEndpointModels
	// ActionSaveEndpointModels makes the TUI fetch the provider /models
	// endpoint and merge the result into models.json (/models save).
	ActionSaveEndpointModels
)

// EffectContext provides methods for commands to interact with TUI.
// TUI implements this interface and passes it to command effects.
type EffectContext interface {
	Mode() string
	SetMode(mode string)
	Model() string
	Workspace() string

	// Session operations
	NewSession(mode, model, workspace string) error
	ClearSession() error
	RenameSession(name string) error
	ListSessions() ([]SessionInfo, error)
	SwitchSession(id string) error

	// Agent persona
	SetAgent(name string) error

	// UI operations
	OpenOverlay(name string)
	CloseOverlay()
	SetInput(value string)
	AppendLine(line LineInfo)
	RefreshView()
	UpdateStatus()
	CloseSlashCompletion()
}

// SessionInfo is a lightweight session descriptor for commands.
type SessionInfo struct {
	ID        string
	Name      string
	Mode      string
	Model     string
	UpdatedAt string
}

// LineInfo describes a line to append to the session.
type LineInfo struct {
	Type       string
	Content    string
	ToolName   string
	ToolInput  string
	ToolOutput string
	Failed     bool
}

// Effect is a side-effect function that commands return to interact with TUI.
type Effect func(ctx EffectContext) Result

// Result is returned by a Command handler.
type Result struct {
	Handled bool
	Output  string
	Exit    bool
	Action  Action
	Data    string // extra context (e.g. new mode name, new session name)
	Effect  Effect // optional: command returns this to perform TUI side-effects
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
	Aliases() []string // additional names that map to this command
	// Match reports whether this command handles the given trimmed input.
	// Commands taking arguments accept their name with or without a trailing
	// argument, so the registry needs no hardcoded prefix table.
	Match(input string) bool
	Handle(input string) Result
	Complete(input string) []Suggestion
	ApplySuggestion(input string, suggestion Suggestion) string
}

// matchName is the standard Match implementation: exact name or name + args.
func matchName(input, name string) bool {
	return input == name || strings.HasPrefix(input, name+" ")
}
