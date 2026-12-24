package slash

import (
	"fmt"
	"strings"
)

// MCPServerInfo is one server's status as shown by /mcp, decoupled from the
// mcp package.
type MCPServerInfo struct {
	Name       string
	State      string // "connected", "error", "disabled"
	Error      string
	ServerInfo string
	Tools      []string
	Resources  []string // "uri — name" entries
	Prompts    []string
	ToolsStale bool
}

// MCPProvider exposes MCP runtime state to the /mcp command.
type MCPProvider struct {
	// Status lists all configured servers with their current state.
	Status func() []MCPServerInfo
	// Reconnect re-establishes one server by name.
	Reconnect func(name string) error
	// Refresh re-discovers tools/resources/prompts from connected servers.
	Refresh func() error
}

// MCPCommand handles /mcp: server status, detail, reconnect and refresh.
type MCPCommand struct {
	Provider MCPProvider
}

func (c *MCPCommand) Name() string  { return "/mcp" }
func (c *MCPCommand) Usage() string { return "/mcp [server|reconnect <server>|refresh]" }
func (c *MCPCommand) Description() string {
	return "查看 MCP 服务器、重连或刷新工具目录"
}
func (c *MCPCommand) Aliases() []string { return nil }
func (c *MCPCommand) Match(input string) bool {
	return matchName(input, "/mcp")
}

func (c *MCPCommand) Handle(input string) Result {
	trimmed := strings.TrimSpace(input)
	arg := strings.TrimSpace(strings.TrimPrefix(trimmed, "/mcp"))
	if c.Provider.Status == nil {
		return Result{Handled: true, Output: "mcp provider not configured"}
	}
	servers := c.Provider.Status()

	if arg == "" {
		return Result{Handled: true, Output: formatMCPSummary(servers)}
	}
	if arg == "refresh" {
		if c.Provider.Refresh == nil {
			return Result{Handled: true, Output: "mcp refresh not available"}
		}
		if err := c.Provider.Refresh(); err != nil {
			return Result{Handled: true, Output: fmt.Sprintf("mcp refresh error: %v", err)}
		}
		return Result{Handled: true, Output: "mcp refreshed\n" + formatMCPSummary(c.Provider.Status())}
	}
	if name, ok := strings.CutPrefix(arg, "reconnect "); ok {
		name = strings.TrimSpace(name)
		if c.Provider.Reconnect == nil {
			return Result{Handled: true, Output: "mcp reconnect not available"}
		}
		if err := c.Provider.Reconnect(name); err != nil {
			return Result{Handled: true, Output: fmt.Sprintf("mcp reconnect %s failed: %v", name, err)}
		}
		return Result{Handled: true, Output: fmt.Sprintf("mcp reconnected %s", name)}
	}
	for _, s := range servers {
		if s.Name == arg {
			return Result{Handled: true, Output: formatMCPDetail(s)}
		}
	}
	return Result{Handled: true, Output: fmt.Sprintf("unknown mcp server: %s\n%s", arg, formatMCPSummary(servers))}
}

func formatMCPSummary(servers []MCPServerInfo) string {
	if len(servers) == 0 {
		return "no mcp servers configured — add them to ~/.tinycode/mcp.json or .tinycode/mcp.json"
	}
	lines := make([]string, 0, len(servers)+1)
	lines = append(lines, "mcp servers:")
	for _, s := range servers {
		line := fmt.Sprintf("- %s: %s", s.Name, s.State)
		switch {
		case s.State == "error" && s.Error != "":
			line += " — " + firstLine(s.Error)
		case s.State == "connected":
			line += fmt.Sprintf(" (%d tools, %d resources, %d prompts)", len(s.Tools), len(s.Resources), len(s.Prompts))
			if s.ToolsStale {
				line += " [tools changed, /mcp refresh]"
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func formatMCPDetail(s MCPServerInfo) string {
	var b strings.Builder
	b.WriteString("mcp server: " + s.Name + " [" + s.State + "]\n")
	if s.ServerInfo != "" {
		b.WriteString("server: " + s.ServerInfo + "\n")
	}
	if s.Error != "" {
		b.WriteString("error: " + s.Error + "\n")
	}
	if len(s.Tools) > 0 {
		b.WriteString("tools: " + strings.Join(s.Tools, ", ") + "\n")
	}
	if len(s.Resources) > 0 {
		b.WriteString("resources:\n")
		for _, r := range s.Resources {
			b.WriteString("  - " + r + "\n")
		}
	}
	if len(s.Prompts) > 0 {
		b.WriteString("prompts: " + strings.Join(s.Prompts, ", ") + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func (c *MCPCommand) Complete(input string) []Suggestion {
	trimmed := strings.TrimSpace(input)
	if trimmed != "/mcp" {
		return nil
	}
	return []Suggestion{
		{Value: "/mcp", Display: "/mcp [server|reconnect <server>|refresh]", Description: c.Description()},
	}
}

func (c *MCPCommand) ApplySuggestion(input string, suggestion Suggestion) string {
	if suggestion.Value == "/mcp" {
		return "/mcp "
	}
	return suggestion.Value
}
