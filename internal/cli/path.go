package cli

import "path/filepath"

func ResolveConfigPath(path string, workdir string) string {
	if path == "" {
		return filepath.Join(workdir, "configs", "config.json")
	}
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(workdir, path)
}
