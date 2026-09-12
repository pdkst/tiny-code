package tools

import (
	"path/filepath"
	"strings"
	"testing"

	"tiny-code/internal/safety"
)

func TestPreviewAndApplyWrite(t *testing.T) {
	root := t.TempDir()
	checker := safety.NewChecker(root, "write", nil, nil)
	tool := NewFileTool(checker)
	path := filepath.Join(root, "note.txt")

	preview, isNew, err := tool.PreviewWrite(path, "hello world\n")
	if err != nil {
		t.Fatalf("PreviewWrite returned error: %v", err)
	}
	if !isNew {
		t.Fatalf("expected isNew=true for file that doesn't exist")
	}
	if !strings.Contains(preview.Diff, "+1 hello world") {
		t.Fatalf("expected diff to contain new content with line number, got %q", preview.Diff)
	}
	if err := tool.ApplyWrite(path, "hello world\n"); err != nil {
		t.Fatalf("ApplyWrite returned error: %v", err)
	}
	content, err := tool.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	if content != "hello world\n" {
		t.Fatalf("unexpected file content %q", content)
	}
}

func TestPreviewEditBuildsUpdatedContent(t *testing.T) {
	root := t.TempDir()
	checker := safety.NewChecker(root, "write", nil, nil)
	tool := NewFileTool(checker)
	path := filepath.Join(root, "note.txt")
	if err := tool.ApplyWrite(path, "hello world\n"); err != nil {
		t.Fatalf("seed write failed: %v", err)
	}
	preview, updated, err := tool.PreviewEdit(path, "world", "tiny-code", false)
	if err != nil {
		t.Fatalf("PreviewEdit returned error: %v", err)
	}
	if !strings.Contains(preview.Diff, "+1 hello tiny-code") {
		t.Fatalf("expected diff to contain replacement with line number, got %q", preview.Diff)
	}
	if updated != "hello tiny-code\n" {
		t.Fatalf("unexpected updated content %q", updated)
	}
}
