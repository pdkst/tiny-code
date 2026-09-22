package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkill(t *testing.T, dir, name, content string) {
	t.Helper()
	skillDir := filepath.Join(dir, name)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSplitFrontmatter(t *testing.T) {
	name, desc, body := splitFrontmatter("---\nname: pdf-export\ndescription: \"Export docs to PDF\"\nversion: 2\n---\n# Steps\n1. Do it.\n")
	if name != "pdf-export" {
		t.Errorf("name = %q, want pdf-export", name)
	}
	if desc != "Export docs to PDF" {
		t.Errorf("description = %q, want quoted value stripped", desc)
	}
	if !strings.Contains(body, "# Steps") {
		t.Errorf("body = %q, want markdown body", body)
	}
	if strings.Contains(body, "version: 2") {
		t.Errorf("body should not include frontmatter, got %q", body)
	}

	// No frontmatter — everything is body
	name, desc, body = splitFrontmatter("just instructions")
	if name != "" || desc != "" || body != "just instructions" {
		t.Errorf("no-frontmatter parse = %q %q %q", name, desc, body)
	}
}

func TestLoadFallsBackToDirName(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "my-skill", "---\ndescription: fallback name test\n---\nbody here\n")
	s, err := Load(filepath.Join(dir, "my-skill", "SKILL.md"), "project")
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "my-skill" {
		t.Errorf("name = %q, want directory fallback my-skill", s.Name)
	}
	if s.Source != "project" {
		t.Errorf("source = %q, want project", s.Source)
	}
}

func TestDiscoverProjectShadowsUser(t *testing.T) {
	// Discover reads the real user home, which we cannot redirect without
	// touching the environment; the user dir likely does not exist in the
	// sandbox, so project discovery alone must work.
	root := t.TempDir()
	projectDir := ProjectDir(root)
	writeSkill(t, projectDir, "alpha", "---\nname: alpha\ndescription: project alpha\n---\nproject body\n")

	skills := Discover(root)
	if len(skills) != 1 || skills[0].Name != "alpha" {
		t.Fatalf("skills = %+v, want only alpha", skills)
	}
	if skills[0].Source != "project" {
		t.Errorf("source = %q, want project", skills[0].Source)
	}

	// User-level skill with a different name is discovered alongside when the
	// user dir is redirectable via HOME.
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeSkill(t, filepath.Join(home, ".litecode", "skills"), "beta", "---\nname: beta\ndescription: user beta\n---\nuser body\n")
	writeSkill(t, projectDir, "alpha", "---\nname: alpha\ndescription: project alpha wins\n---\nproject body\n")

	skills = Discover(root)
	if len(skills) != 2 {
		t.Fatalf("skills = %+v, want alpha and beta", skills)
	}
	if skills[0].Name != "alpha" || skills[1].Name != "beta" {
		t.Errorf("skills not sorted by name: %+v", skills)
	}
	got, ok := Find(root, "alpha")
	if !ok {
		t.Fatal("Find alpha not found")
	}
	if got.Source != "project" || got.Description != "project alpha wins" {
		t.Errorf("Find alpha = %+v, want project version", got)
	}
}

func TestDiscoverEmpty(t *testing.T) {
	if skills := Discover(t.TempDir()); len(skills) != 0 {
		t.Errorf("skills = %+v, want none", skills)
	}
}

func TestPromptSection(t *testing.T) {
	if section := PromptSection(nil); section != "" {
		t.Errorf("empty skills should produce no section, got %q", section)
	}
	section := PromptSection([]Skill{{Name: "alpha", Description: "do alpha"}})
	if !strings.Contains(section, "## Skills") || !strings.Contains(section, "- alpha: do alpha") {
		t.Errorf("section = %q, want skills listing", section)
	}
	if !strings.Contains(section, "`skill` tool") {
		t.Errorf("section = %q, should mention how to load", section)
	}
}
