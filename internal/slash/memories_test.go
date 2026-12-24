package slash

import (
	"strings"
	"testing"

	"tinycode/internal/memory"
)

func setupMemories(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	SetWorkspaceProvider(func() string { return root })
	return root
}

func TestMemoriesListsEntries(t *testing.T) {
	root := setupMemories(t)
	result := Handle("/memories", "read")
	if !result.Handled {
		t.Fatal("expected /memories to be handled")
	}
	if !strings.Contains(result.Output, "memories (0)") {
		t.Fatalf("empty /memories output = %q", result.Output)
	}
	if _, err := memory.Save(root, "ddl-rules", "建表约定", "project", "", "NOT NULL", false); err != nil {
		t.Fatal(err)
	}
	result = Handle("/memories", "read")
	if !strings.Contains(result.Output, "ddl-rules [project/project]") {
		t.Fatalf("/memories output = %q, want the entry line", result.Output)
	}
}

func TestMemoriesOpenReturnsEntryPath(t *testing.T) {
	root := setupMemories(t)
	if _, err := memory.Save(root, "ddl-rules", "", "", "", "NOT NULL", false); err != nil {
		t.Fatal(err)
	}
	result := Handle("/memories open ddl-rules", "read")
	if !result.Handled {
		t.Fatal("expected /memories open to be handled")
	}
	if result.Action != ActionEditMemory {
		t.Fatalf("expected ActionEditMemory, got %v", result.Action)
	}
	want := root + "/.tinycode/memory/ddl-rules.md"
	if result.Data != want {
		t.Fatalf("Data = %q, want %q", result.Data, want)
	}

	unknown := Handle("/memories open missing", "read")
	if !strings.Contains(unknown.Output, "unknown memory") {
		t.Fatalf("unknown open output = %q", unknown.Output)
	}
}

func TestMemoriesDeleteRemovesEntry(t *testing.T) {
	root := setupMemories(t)
	if _, err := memory.Save(root, "stale", "", "", "", "x", false); err != nil {
		t.Fatal(err)
	}
	result := Handle("/memories delete stale", "read")
	if !result.Handled || !strings.Contains(result.Output, "已删除") {
		t.Fatalf("delete output = %q (handled=%t)", result.Output, result.Handled)
	}
	if _, ok := memory.Find(root, "stale"); ok {
		t.Fatal("entry should be gone")
	}
	again := Handle("/memories delete stale", "read")
	if !strings.Contains(again.Output, "unknown memory") {
		t.Fatalf("second delete output = %q, want unknown-memory error", again.Output)
	}
}

func TestMemoriesCompletion(t *testing.T) {
	root := setupMemories(t)
	if _, err := memory.Save(root, "ddl-rules", "建表约定", "", "", "x", false); err != nil {
		t.Fatal(err)
	}
	if got := Complete("/memories"); len(got) != 1 || got[0].Value != "/memories" {
		t.Fatalf("Complete(/memories) = %v, want the plain command (registry fallback)", got)
	}
	got := Complete("/memories o")
	if len(got) != 1 || got[0].Value != "/memories open" {
		t.Fatalf("Complete(/memories o) = %v, want the open suggestion", got)
	}
	got = Complete("/memories ")
	// registry trims input, so a bare trailing space falls back to the
	// command-name suggestion (same as "/memory ").
	if len(got) != 1 || got[0].Value != "/memories" {
		t.Fatalf("Complete(/memories ) = %v, want the plain command fallback", got)
	}
	got = Complete("/memories open ")
	if len(got) != 1 || got[0].Value != "/memories open ddl-rules" {
		t.Fatalf("Complete(/memories open ) = %v, want the entry name", got)
	}
	got = Complete("/memories delete ")
	if len(got) != 1 || got[0].Value != "/memories delete ddl-rules" {
		t.Fatalf("Complete(/memories delete ) = %v, want the entry name", got)
	}
}

func TestMemoriesUnknownSubcommand(t *testing.T) {
	setupMemories(t)
	result := Handle("/memories frobnicate", "read")
	if !result.Handled || !strings.Contains(result.Output, "unknown subcommand") {
		t.Fatalf("output = %q (handled=%t)", result.Output, result.Handled)
	}
}
