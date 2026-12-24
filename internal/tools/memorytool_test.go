package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tinycode/internal/memory"
)

func TestMemoryToolListEmpty(t *testing.T) {
	tool := &MemoryTool{Workspace: t.TempDir()}
	result, err := tool.Execute(context.Background(), map[string]string{"action": "list"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failed {
		t.Fatalf("empty list should not fail: %q", result.Output)
	}
	if !strings.Contains(result.Output, "no memories") {
		t.Errorf("output = %q, want the empty hint", result.Output)
	}
}

func TestMemoryToolSaveReadRoundTrip(t *testing.T) {
	root := t.TempDir()
	tool := &MemoryTool{Workspace: root}

	result, err := tool.Execute(context.Background(), map[string]string{
		"action":      "save",
		"name":        "ddl-rules",
		"content":     "字段默认 NOT NULL",
		"description": "建表约定",
		"type":        "project",
		"scope":       "project",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failed || !strings.Contains(result.Output, "saved") {
		t.Fatalf("save = %q (failed=%t)", result.Output, result.Failed)
	}

	result, err = tool.Execute(context.Background(), map[string]string{"action": "read", "name": "ddl-rules"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failed || !strings.Contains(result.Output, "NOT NULL") || !strings.Contains(result.Output, "[project]") {
		t.Errorf("read = %q (failed=%t)", result.Output, result.Failed)
	}

	// Duplicate save without overwrite reports the conflict
	result, err = tool.Execute(context.Background(), map[string]string{"action": "save", "name": "ddl-rules", "content": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Failed || !strings.Contains(result.Output, "already exists") {
		t.Errorf("duplicate save = %q (failed=%t)", result.Output, result.Failed)
	}

	// ...and with overwrite=true (model booleans arrive stringified) replaces it
	result, err = tool.Execute(context.Background(), map[string]string{
		"action": "save", "name": "ddl-rules", "content": "replaced", "overwrite": "true",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failed {
		t.Fatalf("overwrite save failed: %q", result.Output)
	}
	m, ok := memory.Find(root, "ddl-rules")
	if !ok || !strings.Contains(m.Body, "replaced") {
		t.Fatalf("overwrite not persisted: %+v", m)
	}
}

func TestMemoryToolSaveUserScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tool := &MemoryTool{Workspace: t.TempDir()}

	result, err := tool.Execute(context.Background(), map[string]string{
		"action": "save", "name": "answer-prefs", "content": "用中文回答", "scope": "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failed {
		t.Fatalf("user-scope save failed: %q", result.Output)
	}
	if _, err := os.Stat(filepath.Join(home, ".tinycode", "memory", "answer-prefs.md")); err != nil {
		t.Fatalf("user memory file missing: %v", err)
	}
}

func TestMemoryToolSaveRejectsUnsafeName(t *testing.T) {
	tool := &MemoryTool{Workspace: t.TempDir()}
	result, err := tool.Execute(context.Background(), map[string]string{
		"action": "save", "name": "../escape", "content": "x",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Failed || !strings.Contains(result.Output, "invalid memory name") {
		t.Errorf("result = %q (failed=%t), want an invalid-name failure", result.Output, result.Failed)
	}
}

func TestMemoryToolReadUnknownListsCatalog(t *testing.T) {
	root := t.TempDir()
	if _, err := memory.Save(root, "known", "known entry", "", "", "body", false); err != nil {
		t.Fatal(err)
	}
	tool := &MemoryTool{Workspace: root}
	result, err := tool.Execute(context.Background(), map[string]string{"action": "read", "name": "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Failed || !strings.Contains(result.Output, "known") {
		t.Errorf("result = %q (failed=%t), want catalog in error", result.Output, result.Failed)
	}
}

func TestMemoryToolSearch(t *testing.T) {
	root := t.TempDir()
	if _, err := memory.Save(root, "ddl-rules", "建表约定", "", "", "字段 NOT NULL", false); err != nil {
		t.Fatal(err)
	}
	tool := &MemoryTool{Workspace: root}
	result, err := tool.Execute(context.Background(), map[string]string{"action": "search", "query": "not null"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failed || !strings.Contains(result.Output, "ddl-rules") {
		t.Errorf("search = %q (failed=%t)", result.Output, result.Failed)
	}
	result, err = tool.Execute(context.Background(), map[string]string{"action": "search", "query": "不存在的词"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failed || !strings.Contains(result.Output, "no memories match") {
		t.Errorf("empty search = %q (failed=%t)", result.Output, result.Failed)
	}
}

func TestMemoryToolDelete(t *testing.T) {
	root := t.TempDir()
	if _, err := memory.Save(root, "stale", "old", "", "", "x", false); err != nil {
		t.Fatal(err)
	}
	tool := &MemoryTool{Workspace: root}

	result, err := tool.Execute(context.Background(), map[string]string{"action": "delete", "name": "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Failed {
		t.Errorf("deleting unknown memory should fail, got %q", result.Output)
	}

	result, err = tool.Execute(context.Background(), map[string]string{"action": "delete", "name": "stale"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failed || !strings.Contains(result.Output, "deleted") {
		t.Errorf("delete = %q (failed=%t)", result.Output, result.Failed)
	}
	if _, ok := memory.Find(root, "stale"); ok {
		t.Error("memory should be gone after delete")
	}
}

func TestMemoryToolUnknownAction(t *testing.T) {
	tool := &MemoryTool{Workspace: t.TempDir()}
	result, err := tool.Execute(context.Background(), map[string]string{"action": "wipe"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Failed || !strings.Contains(result.Output, "unknown action") {
		t.Errorf("result = %q (failed=%t), want unknown-action failure", result.Output, result.Failed)
	}
}
