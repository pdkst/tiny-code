package tools

import "sync"

// Registry holds all available tools and provides lookup and definition listing.
// It is safe for concurrent use so external tool sources (MCP) can refresh
// entries while an agentic loop reads definitions.
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

func NewRegistry(files *FileTool, shell *ShellTool, sub *SubAgentTool, todos *TodoStore) *Registry {
	r := &Registry{tools: map[string]Tool{}}
	r.register(&ListFilesTool{files: files})
	r.register(&GrepTool{files: files})
	r.register(&GlobTool{files: files})
	r.register(&ReadFileTool{files: files})
	r.register(&WriteFileTool{files: files})
	r.register(&EditFileTool{files: files})
	r.register(&MkdirTool{files: files})
	r.register(&MoveTool{files: files})
	r.register(&DeleteTool{files: files})
	r.register(&RunShellTool{shell: shell})
	r.register(&SubAgentTool2{sub: sub})
	r.register(&TaskOutputTool{sub: sub})
	r.register(&TodoWriteTool{store: todos})
	r.register(&WebFetchTool{})
	return r
}

func (r *Registry) register(t Tool) {
	r.tools[t.Name()] = t
}

// AddTool registers an additional tool, replacing any existing tool with the
// same name. Used to attach skill and MCP tools after bootstrap.
func (r *Registry) AddTool(t Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.register(t)
}

// SetTools atomically replaces the registrations for the given tool names,
// adding or updating each entry. Used by MCP refresh.
func (r *Registry) SetTools(replace []Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range replace {
		r.register(t)
	}
}

// Remove drops the named tools; missing names are ignored.
func (r *Registry) Remove(names ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, n := range names {
		delete(r.tools, n)
	}
}

// Without returns a copy of the registry excluding the named tools. The
// sub-agent uses it to drop itself (no recursion) and write tools it must not
// invoke.
func (r *Registry) Without(names ...string) *Registry {
	exclude := make(map[string]bool, len(names))
	for _, n := range names {
		exclude[n] = true
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	clone := &Registry{tools: make(map[string]Tool, len(r.tools))}
	for name, t := range r.tools {
		if !exclude[name] {
			clone.tools[name] = t
		}
	}
	return clone
}

// With returns a copy containing only the named tools; unknown names are
// ignored. Sub-agents with a per-definition tool whitelist use it, always
// chained with Without to re-drop recursion/write tools.
func (r *Registry) With(names ...string) *Registry {
	include := make(map[string]bool, len(names))
	for _, n := range names {
		include[n] = true
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	clone := &Registry{tools: make(map[string]Tool, len(names))}
	for name, t := range r.tools {
		if include[name] {
			clone.tools[name] = t
		}
	}
	return clone
}

func (r *Registry) All() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]Tool, 0, len(r.tools))
	for _, t := range r.tools {
		result = append(result, t)
	}
	return result
}

func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}
