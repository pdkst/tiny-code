// Package memory persists durable facts across sessions.
//
// A memory is a markdown file with optional frontmatter (name, description,
// type) followed by the fact body:
//
//	---
//	name: naming-prefs
//	description: 用户偏好中文回答、保留既有中文注释
//	type: user
//	---
//	回答一律使用中文；关键代码的现有注释默认保留……
//
// Two locations are honored, mirroring skill discovery:
//
//	~/.tinycode/memory/             user-global memories (preferences, habits)
//	<workspace>/.tinycode/memory/   project memories (constraints, gotchas)
//
// Project memories shadow user memories with the same name. Files are
// re-scanned on every call, so edits take effect on the next agent round
// without a restart.
package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Type is the free-form category carried in frontmatter; the suggested values
// mirror the usage guidance in PromptSection (user/feedback/project/reference).
const (
	TypeUser      = "user"
	TypeFeedback  = "feedback"
	TypeProject   = "project"
	TypeReference = "reference"
)

// Memory is one discovered memory entry.
type Memory struct {
	Name        string
	Description string
	Type        string
	Path        string // the .md file
	Source      string // "user" or "project"
	Body        string // fact content after the frontmatter
}

// ProjectDir returns the workspace-level memories directory.
func ProjectDir(workspaceRoot string) string {
	return filepath.Join(workspaceRoot, ".tinycode", "memory")
}

// UserDir returns the home-level memories directory (~/.tinycode/memory).
func UserDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".tinycode", "memory")
}

// Discover scans the user and project memory directories. Project memories
// win on name conflicts. Missing or unreadable directories are skipped
// silently so one bad entry never blocks the session.
func Discover(workspaceRoot string) []Memory {
	return discover(ProjectDir(workspaceRoot), UserDir())
}

func discover(projectDir, userDir string) []Memory {
	byName := map[string]Memory{}
	for _, scan := range []struct {
		dir    string
		source string
	}{
		{userDir, "user"},
		{projectDir, "project"},
	} {
		if scan.dir == "" {
			continue
		}
		for _, m := range scanDir(scan.dir, scan.source) {
			byName[m.Name] = m // project is scanned last, so it shadows user
		}
	}
	memories := make([]Memory, 0, len(byName))
	for _, m := range byName {
		memories = append(memories, m)
	}
	sort.Slice(memories, func(i, j int) bool { return memories[i].Name < memories[j].Name })
	return memories
}

// Find returns the named memory from the current discovery set (project wins).
func Find(workspaceRoot, name string) (Memory, bool) {
	for _, m := range Discover(workspaceRoot) {
		if m.Name == name {
			return m, true
		}
	}
	return Memory{}, false
}

// namePattern keeps saved files to flat slugs so a crafted name can never
// escape the memory directory.
var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Save writes one memory file into the requested scope ("project" default or
// "user") and returns the written path. scope resolves case-insensitively.
func Save(workspaceRoot, name, description, memType, scope, body string, overwrite bool) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !namePattern.MatchString(name) {
		return "", fmt.Errorf("invalid memory name %q: use lowercase letters, digits and dashes", name)
	}
	dir := ProjectDir(workspaceRoot)
	if strings.EqualFold(scope, "user") {
		dir = UserDir()
	}
	if dir == "" {
		return "", fmt.Errorf("cannot resolve memory directory")
	}
	if !overwrite {
		if _, ok := Find(workspaceRoot, name); ok {
			return "", fmt.Errorf("memory %q already exists — pass overwrite to replace it", name)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create memory dir: %w", err)
	}
	path := filepath.Join(dir, name+".md")
	var b strings.Builder
	// Frontmatter is only emitted for the fields actually set, keeping
	// hand-edited files diff-friendly.
	if description != "" || memType != "" {
		b.WriteString("---\n")
		if description != "" {
			b.WriteString("description: " + description + "\n")
		}
		if memType != "" {
			b.WriteString("type: " + memType + "\n")
		}
		b.WriteString("---\n\n")
	}
	b.WriteString(strings.TrimRight(body, "\n") + "\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return "", fmt.Errorf("write memory %s: %w", path, err)
	}
	return path, nil
}

// Delete removes the named memory (project entry wins when shadowed).
func Delete(workspaceRoot, name string) error {
	m, ok := Find(workspaceRoot, name)
	if !ok {
		return fmt.Errorf("unknown memory %q", name)
	}
	if err := os.Remove(m.Path); err != nil {
		return fmt.Errorf("delete memory %s: %w", m.Path, err)
	}
	return nil
}

// Search returns entries whose name, description or body contain the query
// (case-insensitive substring). Empty query returns everything.
func Search(workspaceRoot, query string) []Memory {
	query = strings.ToLower(strings.TrimSpace(query))
	memories := Discover(workspaceRoot)
	if query == "" {
		return memories
	}
	out := make([]Memory, 0, len(memories))
	for _, m := range memories {
		haystack := strings.ToLower(m.Name + "\n" + m.Description + "\n" + m.Body)
		if strings.Contains(haystack, query) {
			out = append(out, m)
		}
	}
	return out
}

// PromptSection renders the system-prompt appendix: how to use memory plus
// the current one-line index. Always non-empty so the model knows the tool
// exists even before the first memory is saved.
func PromptSection(workspaceRoot string) string {
	memories := Discover(workspaceRoot)
	var b strings.Builder
	b.WriteString("## Memory\n")
	b.WriteString("Persistent memory stores durable facts across sessions as markdown files. When the user states a lasting preference, corrects your approach, or shares a non-obvious project fact, call the `memory` tool (action=save) to record it; load a full entry with action=read before relying on its details. Entries:")
	if len(memories) == 0 {
		b.WriteString(" none yet")
		return b.String()
	}
	for _, m := range memories {
		b.WriteString("\n- ")
		if m.Type != "" {
			b.WriteString("[" + m.Type + "] ")
		}
		b.WriteString(m.Name)
		if m.Description != "" {
			b.WriteString(": " + m.Description)
		}
	}
	return b.String()
}

// Status renders the /memories listing: one line per entry with type, source
// and location, so the user can audit what the agent has remembered.
func Status(workspaceRoot string) string {
	memories := Discover(workspaceRoot)
	var b strings.Builder
	b.WriteString(fmt.Sprintf("memories (%d):\n", len(memories)))
	if len(memories) == 0 {
		b.WriteString("  (none yet — the agent saves entries via the memory tool)\n")
		return b.String()
	}
	for _, m := range memories {
		lines := strings.Count(strings.TrimSpace(m.Body), "\n") + 1
		b.WriteString(fmt.Sprintf("  %s [%s/%s] — %s (%d lines)\n", m.Name, m.Type, m.Source, m.Path, lines))
	}
	return strings.TrimRight(b.String(), "\n")
}

// scanDir reads every *.md file directly inside dir.
func scanDir(dir, source string) []Memory {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Memory
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		m, err := Load(filepath.Join(dir, entry.Name()), source)
		if err != nil {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Load parses a single memory .md file. The name falls back to the file name
// (sans extension) when the frontmatter has no name field.
func Load(path, source string) (Memory, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Memory{}, err
	}
	name, description, memType, body := splitFrontmatter(string(data))
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), ".md")
	}
	if strings.TrimSpace(body) == "" && strings.TrimSpace(description) == "" {
		return Memory{}, fmt.Errorf("empty memory file %s", path)
	}
	return Memory{
		Name:        name,
		Description: description,
		Type:        memType,
		Path:        path,
		Source:      source,
		Body:        body,
	}, nil
}

// splitFrontmatter splits a leading `---` fenced block into name, description
// and type, returning the remaining markdown body. Files without frontmatter
// are all body.
func splitFrontmatter(text string) (name, description, memType, body string) {
	body = text
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", "", "", strings.TrimSpace(body)
	}
	rest := normalized[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", "", "", strings.TrimSpace(body)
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
		case "type":
			if memType == "" {
				memType = value
			}
		}
	}
	return name, description, memType, body
}
