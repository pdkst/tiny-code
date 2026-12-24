package slash

import (
	"fmt"
	"strings"
	"time"
)

// ExportCommand writes the current session transcript to a Markdown file.
// The host performs the write (ActionExportSession, Data = target path).
type ExportCommand struct{}

func (c *ExportCommand) Name() string        { return "/export" }
func (c *ExportCommand) Usage() string       { return "/export [文件]" }
func (c *ExportCommand) Description() string { return "导出当前会话为 Markdown 文件" }
func (c *ExportCommand) Aliases() []string   { return nil }
func (c *ExportCommand) Match(input string) bool {
	return matchName(input, "/export")
}

func (c *ExportCommand) Handle(input string) Result {
	trimmed := strings.TrimSpace(input)
	target := ""
	if strings.HasPrefix(trimmed, "/export ") {
		target = strings.TrimSpace(strings.TrimPrefix(trimmed, "/export "))
	}
	if target == "" {
		target = defaultExportPath()
	}
	return Result{Handled: true, Action: ActionExportSession, Data: target}
}

// defaultExportPath builds the default export path under .tinycode/exports
// with a timestamped file name.
func defaultExportPath() string {
	return fmt.Sprintf(".tinycode/exports/session-%s.md", time.Now().Format("20060102-150405"))
}

func (c *ExportCommand) Complete(input string) []Suggestion {
	return nil
}

func (c *ExportCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}

// CopyCommand copies the latest assistant reply to the system clipboard via
// the host (ActionCopyLastReply).
type CopyCommand struct{}

func (c *CopyCommand) Name() string        { return "/copy" }
func (c *CopyCommand) Usage() string       { return "/copy" }
func (c *CopyCommand) Description() string { return "复制最后一条助手回复到系统剪贴板" }
func (c *CopyCommand) Aliases() []string   { return nil }
func (c *CopyCommand) Match(input string) bool {
	return matchName(input, "/copy")
}

func (c *CopyCommand) Handle(input string) Result {
	return Result{Handled: true, Action: ActionCopyLastReply}
}

func (c *CopyCommand) Complete(input string) []Suggestion { return nil }

func (c *CopyCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	return suggestion.Value
}
