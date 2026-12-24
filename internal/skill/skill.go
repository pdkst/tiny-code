// Package skill discovers and loads SKILL.md skill definitions.
//
// A skill is a directory containing a SKILL.md with an optional YAML-ish
// frontmatter block (name, description) followed by markdown instructions:
//
//	---
//	name: pdf-export
//	description: Export documents to PDF with correct page setup
//	---
//	Instructions for the model...
//
// Skills are discovered from four directories: the shared .agents/skills
// convention and tinycode's native .tinycode/skills, at both the user home and the
// project workspace. Precedence (later wins on name conflicts): user .agents,
// user .tinycode, project .agents, project .tinycode.
package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Skill is one discovered skill definition.
type Skill struct {
	Name        string
	Description string
	Dir         string // directory containing SKILL.md
	Path        string // SKILL.md path
	Source      string // "project" or "user"
	Body        string // markdown instructions after the frontmatter
}

// ProjectDir returns the workspace-level native skills directory (<workspace>/.tinycode/skills).
func ProjectDir(workspaceRoot string) string {
	return filepath.Join(workspaceRoot, ".tinycode", "skills")
}

// ProjectAgentsDir returns the workspace-level shared skills directory
// (<workspace>/.agents/skills).
func ProjectAgentsDir(workspaceRoot string) string {
	return filepath.Join(workspaceRoot, ".agents", "skills")
}

// UserDir returns the home-level native skills directory (~/.tinycode/skills).
func UserDir() string {
	return homeSubdir(".tinycode", "skills")
}

// UserAgentsDir returns the home-level shared skills directory (~/.agents/skills).
func UserAgentsDir() string {
	return homeSubdir(".agents", "skills")
}

func homeSubdir(parts ...string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(append([]string{home}, parts...)...)
}

// Discover scans user and project skill directories (.agents/skills and
// .tinycode/skills at both levels). Later entries shadow earlier ones on name
// conflicts: project beats user, and .tinycode beats .agents within the same level.
// Missing or unreadable directories are skipped silently so one bad skill
// never blocks the session.
func Discover(workspaceRoot string) []Skill {
	byName := map[string]Skill{}
	for _, scan := range []struct {
		dir    string
		source string
	}{
		{UserAgentsDir(), "user"},
		{UserDir(), "user"},
		{ProjectAgentsDir(workspaceRoot), "project"},
		{ProjectDir(workspaceRoot), "project"},
	} {
		if scan.dir == "" {
			continue
		}
		for _, s := range scanDir(scan.dir, scan.source) {
			byName[s.Name] = s
		}
	}
	skills := make([]Skill, 0, len(byName))
	for _, s := range byName {
		skills = append(skills, s)
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	return skills
}

// Find returns the named skill from the current discovery set.
func Find(workspaceRoot, name string) (Skill, bool) {
	for _, s := range Discover(workspaceRoot) {
		if s.Name == name {
			return s, true
		}
	}
	return Skill{}, false
}

// scanDir reads every immediate subdirectory's SKILL.md in dir.
func scanDir(dir, source string) []Skill {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Skill
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		// Follow symlinks: ~/.agents/skills commonly links managed skills in.
		full := filepath.Join(dir, entry.Name())
		info, err := os.Stat(full)
		if err != nil || !info.IsDir() {
			continue
		}
		s, err := Load(filepath.Join(full, "SKILL.md"), source)
		if err != nil {
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Load parses a single SKILL.md file. The name falls back to the enclosing
// directory name when the frontmatter has no name field.
func Load(path, source string) (Skill, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Skill{}, err
	}
	name, description, body := splitFrontmatter(string(data))
	if name == "" {
		name = filepath.Base(filepath.Dir(path))
	}
	if strings.TrimSpace(body) == "" && strings.TrimSpace(description) == "" {
		return Skill{}, fmt.Errorf("empty skill file %s", path)
	}
	return Skill{
		Name:        name,
		Description: description,
		Dir:         filepath.Dir(path),
		Path:        path,
		Source:      source,
		Body:        body,
	}, nil
}

// splitFrontmatter splits a leading `---` fenced block into its key/value
// pairs (only name and description are honored) and returns the remaining
// markdown body. Files without frontmatter are all body.
func splitFrontmatter(text string) (name, description, body string) {
	body = text
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", "", strings.TrimSpace(body)
	}
	rest := normalized[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", "", strings.TrimSpace(body)
	}
	block := rest[:end]
	after := rest[end+4:] // skip "\n---"
	after = strings.TrimPrefix(after, "\n")
	body = strings.TrimSpace(after)
	for _, line := range strings.Split(block, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch key {
		case "name":
			if name == "" {
				name = value
			}
		case "description":
			if description == "" {
				description = value
			}
		}
	}
	return name, description, body
}

// PromptSection renders the system-prompt appendix listing available skills
// and telling the model how to load one. Returns "" when no skills exist.
func PromptSection(skills []Skill) string {
	if len(skills) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Skills\n")
	b.WriteString("The following skills are available. When the user's task matches one, call the `skill` tool with its name to load the full instructions, then follow them.\n")
	for _, s := range skills {
		b.WriteString("- " + s.Name)
		if s.Description != "" {
			b.WriteString(": " + s.Description)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
