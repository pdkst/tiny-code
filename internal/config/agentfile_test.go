package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverAgentMDFilesProjectOverridesUser(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)

	write := func(path, content string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".tinycode", "agents", "explore.md"), "---\ndescription: user version\ntools: read_file, grep\n---\nUser prompt body.")
	write(filepath.Join(home, ".tinycode", "agents", "notes.md"), "No frontmatter, name from file name.")
	write(filepath.Join(root, ".tinycode", "agents", "explore.md"), "---\ndescription: project version\nmodel: glm-5.3-flash\n---\nProject prompt body.")

	defs := discoverAgentMDFiles(root)
	byName := map[string]AgentDef{}
	for _, def := range defs {
		byName[def.Name] = def
	}

	explore, ok := byName["explore"]
	if !ok {
		t.Fatalf("explore agent missing, got %v", defs)
	}
	if explore.Source != "project" || explore.Description != "project version" {
		t.Fatalf("project definition should win: %+v", explore)
	}
	if explore.Model != "glm-5.3-flash" {
		t.Fatalf("frontmatter model not parsed: %+v", explore)
	}
	if !strings.Contains(explore.Prompt, "Project prompt body") {
		t.Fatalf("prompt body missing: %+v", explore)
	}
	// The tools whitelist lives in the (shadowed) user file; parse it directly.
	userExplore, err := parseAgentMD(filepath.Join(home, ".tinycode", "agents", "explore.md"), "user")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(userExplore.Tools, ",") != "read_file,grep" {
		t.Fatalf("frontmatter tools not parsed: %+v", userExplore)
	}

	notes, ok := byName["notes"]
	if !ok || notes.Source != "user" || notes.Name != "notes" {
		t.Fatalf("file-name fallback failed: %+v", byName)
	}
}

func TestAgentListMergesMDFilesOverJSON(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(root, ".tinycode", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".tinycode", "agents", "reviewer.md"),
		[]byte("---\ndescription: project reviewer\n---\nProject reviewer prompt."), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := Default()
	cfg.Workspace.Root = root
	merged := cfg.AgentList()
	var reviewer *AgentDef
	names := map[string]bool{}
	for i := range merged {
		names[merged[i].Name] = true
		if merged[i].Name == "reviewer" {
			reviewer = &merged[i]
		}
	}
	if reviewer == nil || reviewer.Source != "project" || !strings.Contains(reviewer.Prompt, "Project reviewer prompt") {
		t.Fatalf("md definition should replace the builtin reviewer: %+v", merged)
	}
	for _, builtin := range []string{"default", "architect", "writer"} {
		if !names[builtin] {
			t.Fatalf("builtin %s dropped by merge: %v", builtin, names)
		}
	}
}

func TestSplitAgentFrontmatterNoFrontmatter(t *testing.T) {
	name, desc, tools, model, body := splitAgentFrontmatter("Just a prompt body")
	if name != "" || desc != "" || len(tools) != 0 || model != "" || body != "Just a prompt body" {
		t.Fatalf("unexpected split: %q %q %v %q %q", name, desc, tools, model, body)
	}
}
