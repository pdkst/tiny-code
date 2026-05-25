package tools

// Registry holds all available tools and provides lookup and definition listing.
type Registry struct {
	tools map[string]Tool
}

func NewRegistry(files *FileTool, shell *ShellTool, sub *SubAgentTool) *Registry {
	r := &Registry{tools: map[string]Tool{}}
	r.register(&ListFilesTool{files: files})
	r.register(&SearchTextTool{files: files})
	r.register(&ReadFileTool{files: files})
	r.register(&WriteFileTool{files: files})
	r.register(&EditFileTool{files: files})
	r.register(&RunShellTool{shell: shell})
	r.register(&SubAgentTool2{sub: sub})
	return r
}

func (r *Registry) register(t Tool) {
	r.tools[t.Name()] = t
}

func (r *Registry) All() []Tool {
	result := make([]Tool, 0, len(r.tools))
	for _, t := range r.tools {
		result = append(result, t)
	}
	return result
}

func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}