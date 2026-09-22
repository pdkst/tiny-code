// Package agentsmd loads AGENTS.md workspace-instruction files.
//
// Two locations are honored, mirroring the skill discovery layout:
//
//	<workspace>/AGENTS.md      project instructions (usually committed)
//	~/.litecode/AGENTS.md      user-global instructions
//
// Both are optional; their markdown content is appended to the system prompt
// so the model follows project conventions. Files are re-read on every call,
// so edits take effect on the next agent round without a restart.
package agentsmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FileName is the conventional workspace-instructions file name.
const FileName = "AGENTS.md"

// File is one discovered AGENTS.md file.
type File struct {
	Path    string
	Exists  bool
	Content string
}

// Project returns the workspace-root AGENTS.md.
func Project(root string) File {
	return read(filepath.Join(root, FileName))
}

// User returns the user-global ~/.litecode/AGENTS.md.
func User() File {
	home, err := os.UserHomeDir()
	if err != nil {
		return File{}
	}
	return read(filepath.Join(home, ".litecode", FileName))
}

func read(path string) File {
	data, err := os.ReadFile(path)
	if err != nil {
		return File{Path: path}
	}
	return File{Path: path, Exists: true, Content: string(data)}
}

// Section renders the system-prompt appendix built from the project and
// user-global AGENTS.md (project first). Returns "" when neither exists.
func Section(root string) string {
	project, user := Project(root), User()
	if !project.Exists && !user.Exists {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Workspace Instructions (AGENTS.md)\n")
	b.WriteString("The user keeps project conventions in AGENTS.md. Follow them while working in this workspace.\n")
	if project.Exists {
		b.WriteString("\n### " + project.Path + "\n\n" + strings.TrimSpace(project.Content) + "\n")
	}
	if user.Exists {
		b.WriteString("\n### " + user.Path + " (user-global)\n\n" + strings.TrimSpace(user.Content) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// maxPreviewLines caps how much of a file /memory prints.
const maxPreviewLines = 80

// Status renders the /memory overview: both file paths, whether they exist,
// and their content (truncated when very long).
func Status(root string) string {
	project, user := Project(root), User()
	var b strings.Builder
	b.WriteString("memory files (AGENTS.md):\n")
	b.WriteString("  " + describe(project, "project") + "\n")
	b.WriteString("  " + describe(user, "user-global") + "\n")
	if !project.Exists && !user.Exists {
		b.WriteString("nothing loaded yet — run /init to generate the project file\n")
		return b.String()
	}
	for _, f := range []File{project, user} {
		if !f.Exists {
			continue
		}
		b.WriteString("\n" + f.Path + ":\n")
		b.WriteString(preview(f.Content))
	}
	return strings.TrimRight(b.String(), "\n")
}

func describe(f File, source string) string {
	if !f.Exists {
		return f.Path + " — not found (" + source + ")"
	}
	return fmt.Sprintf("%s — %d lines (%s)", f.Path, strings.Count(strings.TrimSpace(f.Content), "\n")+1, source)
}

func preview(content string) string {
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	if len(lines) > maxPreviewLines {
		return strings.Join(lines[:maxPreviewLines], "\n") + fmt.Sprintf("\n... (%d more lines)", len(lines)-maxPreviewLines)
	}
	return strings.Join(lines, "\n")
}
