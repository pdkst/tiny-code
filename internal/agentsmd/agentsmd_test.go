package agentsmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSectionEmptyWhenNoFiles(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root) // keep the user-level file out of the way
	if got := Section(root); got != "" {
		t.Fatalf("Section() = %q, want empty", got)
	}
}

func TestSectionProjectOnly(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	project := "use go test ./... to run tests"
	if err := os.WriteFile(filepath.Join(root, FileName), []byte(project+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Section(root)
	if !strings.Contains(got, "## Workspace Instructions (AGENTS.md)") {
		t.Fatalf("Section() missing header: %q", got)
	}
	if !strings.Contains(got, project) {
		t.Fatalf("Section() missing project content: %q", got)
	}
	if strings.Contains(got, "(user-global)") {
		t.Fatalf("Section() should not mention user-global file: %q", got)
	}
}

func TestSectionProjectShadowsAndUserAppends(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(root, FileName), []byte("project rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	userDir := filepath.Join(home, ".litecode")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, FileName), []byte("user rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Section(root)
	pi := strings.Index(got, "project rule")
	ui := strings.Index(got, "user rule")
	if pi < 0 || ui < 0 {
		t.Fatalf("Section() = %q, want both rules", got)
	}
	if pi > ui {
		t.Fatalf("project section should come before user-global: %q", got)
	}
}

func TestUserOnly(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	userDir := filepath.Join(home, ".litecode")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, FileName), []byte("user rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Section(root)
	if !strings.Contains(got, "user rule") || !strings.Contains(got, "(user-global)") {
		t.Fatalf("Section() = %q, want user-global content", got)
	}
}

func TestStatusReportsMissingAndExisting(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	status := Status(root)
	if !strings.Contains(status, "not found (project)") || !strings.Contains(status, "not found (user-global)") {
		t.Fatalf("Status() = %q, want both files reported missing", status)
	}
	if !strings.Contains(status, "/init") {
		t.Fatalf("Status() should hint at /init: %q", status)
	}
	if err := os.WriteFile(filepath.Join(root, FileName), []byte("rule one\nrule two"), 0o644); err != nil {
		t.Fatal(err)
	}
	status = Status(root)
	if !strings.Contains(status, "2 lines (project)") || !strings.Contains(status, "rule two") {
		t.Fatalf("Status() = %q, want project content preview", status)
	}
}

func TestPreviewTruncatesLongFiles(t *testing.T) {
	content := strings.Repeat("line\n", maxPreviewLines+10)
	got := preview(content)
	if !strings.Contains(got, "more lines") {
		t.Fatalf("preview() = %q, want truncation note", got)
	}
	if strings.Count(got, "line") != maxPreviewLines+1 { // maxPreviewLines lines + the "... more" note
		t.Fatalf("preview() should keep %d lines, got %q", maxPreviewLines, got)
	}
}
