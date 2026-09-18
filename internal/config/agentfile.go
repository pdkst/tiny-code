package config

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Claude-Code-style agent definition markdown files. Two locations merge into
// the agent pool (main-conversation personas and sub_agent subagent_type both
// select from it); project files shadow user files on the same name:
//
//	~/.tinycode/agents/<name>.md            (user)
//	<workspace>/.tinycode/agents/<name>.md  (project)
//
// Format: optional frontmatter (name, description, tools, model) followed by
// the agent's system prompt as the markdown body:
//
//	---
//	description: 快速定位代码、收集上下文
//	tools: read_file, grep, glob, list_files, run_shell
//	model: claude-haiku-4-5
//	---
//	You are a code-exploration specialist...
//
// name falls back to the file name. Definitions re-scan on every AgentList
// call, so edits take effect on the next round without a restart (same
// philosophy as AGENTS.md); the scan is a handful of stat/read calls.

// UserAgentsMDDir returns ~/.tinycode/agents ("" when home is unavailable).
func UserAgentsMDDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".tinycode", "agents")
}

// ProjectAgentsMDDir returns <workspace>/.tinycode/agents.
func ProjectAgentsMDDir(workspaceRoot string) string {
	if workspaceRoot == "" {
		return ""
	}
	return filepath.Join(workspaceRoot, ".tinycode", "agents")
}

// discoverAgentMDFiles scans both agent md directories, project entries last
// so they win on name conflicts.
func discoverAgentMDFiles(workspaceRoot string) []AgentDef {
	byName := map[string]AgentDef{}
	for _, scan := range []struct {
		dir    string
		source string
	}{
		{UserAgentsMDDir(), "user"},
		{ProjectAgentsMDDir(workspaceRoot), "project"},
	} {
		if scan.dir == "" {
			continue
		}
		for _, def := range scanAgentsMDDir(scan.dir, scan.source) {
			byName[def.Name] = def
		}
	}
	defs := make([]AgentDef, 0, len(byName))
	for _, def := range byName {
		defs = append(defs, def)
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].Name < defs[j].Name })
	return defs
}

func scanAgentsMDDir(dir, source string) []AgentDef {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []AgentDef
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			continue
		}
		def, err := parseAgentMD(filepath.Join(dir, entry.Name()), source)
		if err != nil {
			continue // one bad file never blocks the pool
		}
		out = append(out, def)
	}
	return out
}

// parseAgentMD parses one agent definition file. Unusable files (no prompt
// body, empty name) return an error and are skipped by the caller.
func parseAgentMD(path, source string) (AgentDef, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return AgentDef{}, err
	}
	name, description, tools, model, body := splitAgentFrontmatter(string(data))
	if name == "" {
		base := filepath.Base(path)
		name = strings.TrimSuffix(base, filepath.Ext(base))
	}
	if strings.TrimSpace(body) == "" || strings.TrimSpace(name) == "" {
		return AgentDef{}, os.ErrInvalid
	}
	return AgentDef{
		Name:        name,
		Description: description,
		Prompt:      body,
		Tools:       tools,
		Model:       model,
		Source:      source,
	}, nil
}

// splitAgentFrontmatter splits a leading `---` fenced block into its fields
// and returns the remaining markdown body. Files without frontmatter are all
// body; only name/description/tools/model are honored.
func splitAgentFrontmatter(text string) (name, description string, tools []string, model, body string) {
	body = text
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", "", nil, "", strings.TrimSpace(body)
	}
	rest := normalized[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", "", nil, "", strings.TrimSpace(body)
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
		case "model":
			if model == "" {
				model = value
			}
		case "tools":
			if len(tools) == 0 {
				for _, t := range strings.Split(value, ",") {
					if t = strings.TrimSpace(t); t != "" {
						tools = append(tools, t)
					}
				}
			}
		}
	}
	return name, description, tools, model, body
}

// mergeAgentDefs overlays defs on base by name: overlay entries replace base
// entries with the same name (keeping base position) and new names are
// appended in sorted order.
func mergeAgentDefs(base, overlay []AgentDef) []AgentDef {
	if len(overlay) == 0 {
		return base
	}
	byName := make(map[string]AgentDef, len(overlay))
	for _, def := range overlay {
		byName[def.Name] = def
	}
	merged := make([]AgentDef, 0, len(base)+len(overlay))
	seen := make(map[string]bool, len(base)+len(overlay))
	for _, def := range base {
		if replacement, ok := byName[def.Name]; ok {
			merged = append(merged, replacement)
		} else {
			merged = append(merged, def)
		}
		seen[def.Name] = true
	}
	var additions []string
	for name := range byName {
		if !seen[name] {
			additions = append(additions, name)
		}
	}
	sort.Strings(additions)
	for _, name := range additions {
		merged = append(merged, byName[name])
	}
	return merged
}
