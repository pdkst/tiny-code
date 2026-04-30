package tools

import "tiny-code/internal/safety"

func (t *FileTool) Workspace() string {
	return t.checker.Workspace
}

func (t *FileTool) Checker() *safety.Checker {
	return t.checker
}

func (t *FileTool) SetMode(mode string) {
	t.checker.SetMode(safety.ParseMode(mode))
}
