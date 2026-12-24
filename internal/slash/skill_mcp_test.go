package slash

import (
	"strings"
	"testing"
)

func TestSkillCommandListsAndShows(t *testing.T) {
	cmd := &SkillCommand{Provider: func() []SkillEntry {
		return []SkillEntry{
			{Name: "alpha", Description: "do alpha", Source: "project", Path: "/p/.tinycode/skills/alpha/SKILL.md"},
			{Name: "beta", Source: "user", Path: "/u/.tinycode/skills/beta/SKILL.md"},
		}
	}}

	result := cmd.Handle("/skill")
	if !result.Handled || !strings.Contains(result.Output, "- alpha — do alpha [project]") {
		t.Errorf("list output = %q", result.Output)
	}
	if !strings.Contains(result.Output, "- beta [user]") {
		t.Errorf("list output missing beta: %q", result.Output)
	}

	result = cmd.Handle("/skill alpha")
	if !result.Handled || !strings.Contains(result.Output, "skill: alpha [project]") ||
		!strings.Contains(result.Output, "path: /p/.tinycode/skills/alpha/SKILL.md") {
		t.Errorf("detail output = %q", result.Output)
	}

	result = cmd.Handle("/skill missing")
	if !result.Handled || !strings.Contains(result.Output, "unknown skill: missing") {
		t.Errorf("unknown output = %q", result.Output)
	}
}

func TestSkillCommandEmptyAndUnconfigured(t *testing.T) {
	empty := &SkillCommand{Provider: func() []SkillEntry { return nil }}
	result := empty.Handle("/skill")
	if !strings.Contains(result.Output, "no skills found") {
		t.Errorf("empty output = %q", result.Output)
	}
	unconfigured := &SkillCommand{}
	if out := unconfigured.Handle("/skill").Output; !strings.Contains(out, "not configured") {
		t.Errorf("unconfigured output = %q", out)
	}
}

func TestMCPCommandSummaryDetailRefresh(t *testing.T) {
	cmd := &MCPCommand{Provider: MCPProvider{
		Status: func() []MCPServerInfo {
			return []MCPServerInfo{
				{Name: "files", State: "connected", ServerInfo: "fs 1.0", Tools: []string{"mcp__files__read"}, Resources: []string{"file:///a.txt — a.txt"}},
				{Name: "broken", State: "error", Error: "connection refused\nmore detail"},
			}
		},
		Refresh: func() error { return nil },
	}}

	result := cmd.Handle("/mcp")
	if !strings.Contains(result.Output, "- files: connected (1 tools, 1 resources, 0 prompts)") {
		t.Errorf("summary = %q", result.Output)
	}
	if !strings.Contains(result.Output, "- broken: error — connection refused") {
		t.Errorf("summary missing error server: %q", result.Output)
	}

	result = cmd.Handle("/mcp files")
	if !strings.Contains(result.Output, "mcp server: files [connected]") ||
		!strings.Contains(result.Output, "server: fs 1.0") ||
		!strings.Contains(result.Output, "tools: mcp__files__read") ||
		!strings.Contains(result.Output, "- file:///a.txt — a.txt") {
		t.Errorf("detail = %q", result.Output)
	}

	result = cmd.Handle("/mcp refresh")
	if !strings.Contains(result.Output, "mcp refreshed") {
		t.Errorf("refresh = %q", result.Output)
	}

	result = cmd.Handle("/mcp ghost")
	if !strings.Contains(result.Output, "unknown mcp server: ghost") {
		t.Errorf("unknown server = %q", result.Output)
	}
}

func TestMCPCommandReconnect(t *testing.T) {
	reconnected := ""
	cmd := &MCPCommand{Provider: MCPProvider{
		Status:    func() []MCPServerInfo { return nil },
		Reconnect: func(name string) error { reconnected = name; return nil },
	}}
	cmd.Handle("/mcp reconnect files")
	if reconnected != "files" {
		t.Errorf("reconnected = %q, want files", reconnected)
	}
}

func TestMCPCommandEmptyConfigured(t *testing.T) {
	cmd := &MCPCommand{Provider: MCPProvider{Status: func() []MCPServerInfo { return nil }}}
	if out := cmd.Handle("/mcp").Output; !strings.Contains(out, "no mcp servers configured") {
		t.Errorf("empty output = %q", out)
	}
}

func TestRegistryDispatchesSkillAndMCPWithArgs(t *testing.T) {
	reg := NewRegistry()
	if cmd, ok := reg.commands["/skill"].(*SkillCommand); ok {
		cmd.Provider = func() []SkillEntry { return []SkillEntry{{Name: "x", Source: "user"}} }
	}
	if cmd, ok := reg.commands["/mcp"].(*MCPCommand); ok {
		cmd.Provider = MCPProvider{Status: func() []MCPServerInfo {
			return []MCPServerInfo{{Name: "srv", State: "connected"}}
		}}
	}
	result := reg.Handle("/skill x")
	if !strings.Contains(result.Output, "skill: x [user]") {
		t.Errorf("registry /skill x = %q", result.Output)
	}
	result = reg.Handle("/mcp srv")
	if !strings.Contains(result.Output, "mcp server: srv [connected]") {
		t.Errorf("registry /mcp srv = %q", result.Output)
	}
}
