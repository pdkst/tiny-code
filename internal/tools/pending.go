package tools

import "strings"

type PendingWrite struct {
	ToolUseID string // ID of the tool_use block that triggered this pending write
	Path      string
	Content   string
	Diff      string
	IsNew     bool // true when writing a new file that doesn't exist yet
}

func ParseWritePayload(input string) (string, string, bool) {
	parts := strings.SplitN(input, "|", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return strings.TrimSpace(parts[0]), parts[1], true
}

func ParseEditPayload(input string) (string, string, string, bool) {
	parts := strings.SplitN(input, "|", 3)
	if len(parts) != 3 {
		return "", "", "", false
	}
	return strings.TrimSpace(parts[0]), parts[1], parts[2], true
}
