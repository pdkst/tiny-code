package tools

import "strings"

type PendingWrite struct {
	Path    string
	Content string
	Diff    string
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
