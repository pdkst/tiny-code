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
	home := t.TempDir()
	t.Setenv("HOME", home)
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

	// User-level skill with a different name is discovered alongside.
	writeSkill(t, filepath.Join(home, ".tinycode", "skills"), "beta", "---\nname: beta\ndescription: user beta\n---\nuser body\n")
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

func TestDiscoverAgentsDirsAndPrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()

	// User-level ~/.agents/skills and project-level .agents/skills are scanned.
	writeSkill(t, filepath.Join(home, ".agents", "skills"), "user-agents", "---\nname: user-agents\ndescription: from ~/.agents\n---\nua body\n")
	writeSkill(t, filepath.Join(root, ".agents", "skills"), "proj-agents", "---\nname: proj-agents\ndescription: from .agents\n---\npa body\n")

	// Same-level .tinycode wins over .agents.
	writeSkill(t, filepath.Join(home, ".agents", "skills"), "shared-user", "---\nname: shared-user\ndescription: user agents\n---\nbody\n")
	writeSkill(t, filepath.Join(home, ".tinycode", "skills"), "shared-user", "---\nname: shared-user\ndescription: user tc\n---\nbody\n")
	writeSkill(t, filepath.Join(root, ".agents", "skills"), "shared-proj", "---\nname: shared-proj\ndescription: project agents\n---\nbody\n")
	writeSkill(t, filepath.Join(root, ".tinycode", "skills"), "shared-proj", "---\nname: shared-proj\ndescription: project tc\n---\nbody\n")

	// Project (even .agents) wins over user (even .tinycode).
	writeSkill(t, filepath.Join(home, ".tinycode", "skills"), "cross", "---\nname: cross\ndescription: user tc\n---\nbody\n")
	writeSkill(t, filepath.Join(root, ".agents", "skills"), "cross", "---\nname: cross\ndescription: project agents\n---\nbody\n")

	// Symlinked skill directories under .agents/skills are followed.
	external := t.TempDir()
	writeSkill(t, external, "linked", "---\nname: linked\ndescription: via symlink\n---\nlinked body\n")
	if err := os.Symlink(filepath.Join(external, "linked"), filepath.Join(home, ".agents", "skills", "linked")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	skills := Discover(root)
	want := map[string]struct {
		desc, source string
	}{
		"cross":       {"project agents", "project"},
		"linked":      {"via symlink", "user"},
		"proj-agents": {"from .agents", "project"},
		"shared-proj": {"project tc", "project"},
		"shared-user": {"user tc", "user"},
		"user-agents": {"from ~/.agents", "user"},
	}
	if len(skills) != len(want) {
		t.Fatalf("skills = %+v, want %d entries", skills, len(want))
	}
	for i, s := range skills {
		w, ok := want[s.Name]
		if !ok {
			t.Errorf("unexpected skill %q", s.Name)
			continue
		}
		if s.Description != w.desc || s.Source != w.source {
			t.Errorf("%s = (%q, %q), want (%q, %q)", s.Name, s.Description, s.Source, w.desc, w.source)
		}
		if i > 0 && skills[i-1].Name > s.Name {
			t.Errorf("skills not sorted: %+v", skills)
		}
	}
	if s, ok := Find(root, "linked"); !ok || !strings.Contains(s.Body, "linked body") {
		t.Errorf("symlinked skill not loadable: %+v ok=%v", s, ok)
	}
}

func TestDiscoverEmpty(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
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
