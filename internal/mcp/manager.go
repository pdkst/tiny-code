package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"tiny-code/internal/config"
	"tiny-code/internal/logger"
)

func seconds(n int) time.Duration {
	return time.Duration(n) * time.Second
}

// ServerConfigNameless… keep godoc accurate: Manager connects the configured
// MCP servers, discovers their capabilities and exposes them for registration
// in the tool registry and the /mcp command.

// Manager tracks one Client per configured MCP server.
type Manager struct {
	servers map[string]config.MCPServerConfig
	logger  *logger.Logger

	mu      sync.Mutex
	clients map[string]*Client
	states  map[string]*ServerStatus
	catalog map[string]*ServerCatalog
}

// ServerStatus is the runtime state of one configured server.
type ServerStatus struct {
	Name       string `json:"name"`
	State      string `json:"state"` // "connected", "error", "disabled"
	Error      string `json:"error,omitempty"`
	ServerInfo string `json:"server_info,omitempty"`
	Tools      int    `json:"tools"`
	Resources  int    `json:"resources"`
	Prompts    int    `json:"prompts"`
	ToolsStale bool   `json:"tools_stale,omitempty"` // server signaled list_changed
}

// ServerCatalog is one server's discovered capabilities.
type ServerCatalog struct {
	Tools     []Tool
	Resources []Resource
	Prompts   []Prompt
}

// RegisteredTool pairs an MCP tool with its server for registry registration.
type RegisteredTool struct {
	Server string
	Tool   Tool
}

// NewManager records the server configuration; use Start to connect.
func NewManager(servers map[string]config.MCPServerConfig, logr *logger.Logger) *Manager {
	if servers == nil {
		servers = map[string]config.MCPServerConfig{}
	}
	return &Manager{
		servers: servers,
		logger:  logr,
		clients: map[string]*Client{},
		states:  map[string]*ServerStatus{},
		catalog: map[string]*ServerCatalog{},
	}
}

// Start connects every enabled server. Failures are recorded per server and
// logged; they never abort startup.
func (m *Manager) Start(ctx context.Context) {
	for _, name := range m.names() {
		cfg := m.servers[name]
		if cfg.Disabled {
			m.mu.Lock()
			m.states[name] = &ServerStatus{Name: name, State: "disabled"}
			m.mu.Unlock()
			continue
		}
		if err := m.Connect(ctx, name); err != nil {
			m.logger.Errorf("mcp: %v", err)
		}
	}
}

// names returns sorted server names for deterministic startup.
func (m *Manager) names() []string {
	names := make([]string, 0, len(m.servers))
	for name := range m.servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// EnabledServers returns the sorted names of servers that are not disabled.
func (m *Manager) EnabledServers() []string {
	var out []string
	for _, name := range m.names() {
		if !m.servers[name].Disabled {
			out = append(out, name)
		}
	}
	return out
}

// Connect dials one server and discovers its capabilities.
func (m *Manager) Connect(ctx context.Context, name string) error {
	cfg, ok := m.servers[name]
	if !ok {
		return fmt.Errorf("mcp server %q: not configured", name)
	}
	client, err := m.dial(ctx, name, cfg)
	if err != nil {
		m.mu.Lock()
		m.states[name] = &ServerStatus{Name: name, State: "error", Error: err.Error()}
		m.mu.Unlock()
		return err
	}
	dialCtx, cancel := context.WithTimeout(context.Background(), seconds(cfg.CallTimeout()))
	defer cancel()
	catalog, err := m.discover(dialCtx, client)
	if err != nil {
		_ = client.Close()
		m.mu.Lock()
		m.states[name] = &ServerStatus{Name: name, State: "error", Error: err.Error()}
		m.mu.Unlock()
		return fmt.Errorf("mcp server %q: discover: %w", name, err)
	}
	m.mu.Lock()
	m.clients[name] = client
	m.catalog[name] = catalog
	m.states[name] = &ServerStatus{
		Name:       name,
		State:      "connected",
		ServerInfo: catalog.serverLabel(client),
		Tools:      len(catalog.Tools),
		Resources:  len(catalog.Resources),
		Prompts:    len(catalog.Prompts),
	}
	m.mu.Unlock()
	m.logger.Infof("mcp: connected %s (%s) tools=%d resources=%d prompts=%d",
		name, catalog.serverLabel(client), len(catalog.Tools), len(catalog.Resources), len(catalog.Prompts))
	return nil
}

func (m *Manager) dial(ctx context.Context, name string, cfg config.MCPServerConfig) (*Client, error) {
	timeoutSeconds := cfg.CallTimeout()
	if t := transportFor(name, cfg); t != nil {
		return NewClient(name, t, timeoutSeconds)
	}
	return nil, fmt.Errorf("mcp server %q: either command or url is required", name)
}

func transportFor(name string, cfg config.MCPServerConfig) Transport {
	if cfg.URL != "" {
		return NewHTTPTransport(HTTPConfig{
			Name:    name,
			URL:     cfg.URL,
			Headers: cfg.Headers,
			Timeout: seconds(cfg.CallTimeout()),
		})
	}
	if cfg.Command != "" {
		return mustStdio(name, cfg)
	}
	return nil
}

func mustStdio(name string, cfg config.MCPServerConfig) Transport {
	t, err := NewStdioTransport(StdioConfig{Name: name, Command: cfg.Command, Args: cfg.Args, Env: cfg.Env})
	if err != nil {
		// Return a failing placeholder so the error surfaces through the
		// normal initialize path with a consistent shape.
		return errorTransport{err}
	}
	return t
}

// errorTransport fails every call with the original spawn error.
type errorTransport struct{ err error }

func (t errorTransport) Send(context.Context, string, interface{}) (json.RawMessage, error) {
	return nil, t.err
}
func (t errorTransport) Notify(string, interface{}) error { return t.err }
func (t errorTransport) Close() error                     { return nil }

func (m *Manager) discover(ctx context.Context, client *Client) (*ServerCatalog, error) {
	catalog := &ServerCatalog{}
	tools, err := client.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	catalog.Tools = tools
	// Resources and prompts are optional server capabilities; a method-not-
	// found error just means the server does not offer them.
	if resources, err := client.ListResources(ctx); err == nil {
		catalog.Resources = resources
	}
	if prompts, err := client.ListPrompts(ctx); err == nil {
		catalog.Prompts = prompts
	}
	return catalog, nil
}

func (c *ServerCatalog) serverLabel(client *Client) string {
	info := client.ServerDescription()
	if info.Name == "" {
		return "unknown server"
	}
	if info.Version != "" {
		return info.Name + " " + info.Version
	}
	return info.Name
}

// Client returns the connected client for a server.
func (m *Manager) Client(name string) (*Client, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.clients[name]
	return c, ok
}

// Status returns the current state of every configured server, sorted by name.
func (m *Manager) Status() []ServerStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ServerStatus, 0, len(m.states))
	for _, name := range m.names() {
		if s, ok := m.states[name]; ok {
			st := *s
			if c, ok := m.clients[name]; ok {
				st.ToolsStale = c.ToolsChanged()
			}
			out = append(out, st)
		} else {
			out = append(out, ServerStatus{Name: name, State: "error", Error: "never started"})
		}
	}
	return out
}

// Tools lists every discovered MCP tool across connected servers.
func (m *Manager) Tools() []RegisteredTool {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []RegisteredTool
	for _, name := range m.names() {
		if catalog, ok := m.catalog[name]; ok {
			for _, t := range catalog.Tools {
				out = append(out, RegisteredTool{Server: name, Tool: t})
			}
		}
	}
	return out
}

// HasResources reports whether any connected server exposes resources.
func (m *Manager) HasResources() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, catalog := range m.catalog {
		if len(catalog.Resources) > 0 {
			return true
		}
	}
	return false
}

// HasPrompts reports whether any connected server exposes prompts.
func (m *Manager) HasPrompts() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, catalog := range m.catalog {
		if len(catalog.Prompts) > 0 {
			return true
		}
	}
	return false
}

// CatalogResources returns "uri — name" entries for one server's resources.
func (m *Manager) CatalogResources(server string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	catalog, ok := m.catalog[server]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(catalog.Resources))
	for _, r := range catalog.Resources {
		if r.Name != "" {
			out = append(out, r.URI+" — "+r.Name)
		} else {
			out = append(out, r.URI)
		}
	}
	return out
}

// CatalogPrompts returns one server's prompt names.
func (m *Manager) CatalogPrompts(server string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	catalog, ok := m.catalog[server]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(catalog.Prompts))
	for _, p := range catalog.Prompts {
		out = append(out, p.Name)
	}
	return out
}

// ReadResource reads a resource from the named server.
func (m *Manager) ReadResource(ctx context.Context, server, uri string) (*ReadResourceResult, error) {
	client, ok := m.Client(server)
	if !ok {
		return nil, fmt.Errorf("mcp server %q is not connected", server)
	}
	return client.ReadResource(ctx, uri)
}

// CallTool invokes a tool on the named server with raw JSON arguments.
func (m *Manager) CallTool(ctx context.Context, server, tool string, arguments json.RawMessage, timeoutSeconds int) (*CallToolResult, error) {
	client, ok := m.Client(server)
	if !ok {
		return nil, fmt.Errorf("mcp server %q is not connected", server)
	}
	if timeoutSeconds <= 0 {
		if cfg, ok := m.servers[server]; ok {
			timeoutSeconds = cfg.CallTimeout()
		} else {
			timeoutSeconds = 30
		}
	}
	ctx, cancel := context.WithTimeout(ctx, seconds(timeoutSeconds))
	defer cancel()
	return client.CallTool(ctx, tool, arguments)
}

// GetPrompt renders a prompt template from the named server.
func (m *Manager) GetPrompt(ctx context.Context, server, name string, argumentsJSON []byte) (*GetPromptResult, error) {
	client, ok := m.Client(server)
	if !ok {
		return nil, fmt.Errorf("mcp server %q is not connected", server)
	}
	return client.GetPrompt(ctx, name, argumentsJSON)
}

// Reconnect drops and re-establishes one server, refreshing its catalog.
func (m *Manager) Reconnect(ctx context.Context, name string) error {
	cfg, ok := m.servers[name]
	if !ok {
		return fmt.Errorf("mcp server %q: not configured", name)
	}
	m.mu.Lock()
	if old, ok := m.clients[name]; ok {
		delete(m.clients, name)
		go old.Close()
	}
	m.mu.Unlock()
	if cfg.Disabled {
		m.mu.Lock()
		m.states[name] = &ServerStatus{Name: name, State: "disabled"}
		m.mu.Unlock()
		return nil
	}
	return m.Connect(ctx, name)
}

// Refresh re-discovers tools/resources/prompts from every connected server so
// registry entries follow mid-session changes (tools/list_changed etc).
func (m *Manager) Refresh(ctx context.Context) error {
	m.mu.Lock()
	names := make([]string, 0, len(m.clients))
	for name := range m.clients {
		names = append(names, name)
	}
	m.mu.Unlock()
	var firstErr error
	for _, name := range names {
		m.mu.Lock()
		client := m.clients[name]
		m.mu.Unlock()
		catalog, err := m.discover(ctx, client)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		m.mu.Lock()
		m.catalog[name] = catalog
		if st, ok := m.states[name]; ok {
			st.Tools = len(catalog.Tools)
			st.Resources = len(catalog.Resources)
			st.Prompts = len(catalog.Prompts)
			st.ServerInfo = catalog.serverLabel(client)
		}
		m.mu.Unlock()
	}
	return firstErr
}

// Close shuts every connection down.
func (m *Manager) Close() {
	m.mu.Lock()
	clients := m.clients
	m.clients = map[string]*Client{}
	m.mu.Unlock()
	for _, c := range clients {
		_ = c.Close()
	}
}
