package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"tiny-code/internal/safety"
)

// maxGrepMatches caps grep output lines; larger result sets are truncated with
// a notice so a pathological pattern cannot flood the context window.
const maxGrepMatches = 200

// maxGlobMatches caps glob output the same way.
const maxGlobMatches = 200

// skipSearchDir reports whether a directory subtree is excluded from
// grep/glob walks: VCS internals, dependency trees and the session cache are
// never what the model is looking for.
func skipSearchDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor"
}

// globToRegex compiles a glob pattern into a matcher over slash-separated
// relative paths. `**` matches any number of path segments (including none),
// `*`/`?` never cross a separator.
func globToRegex(pattern string) (*regexp.Regexp, error) {
	segs := strings.Split(filepath.ToSlash(pattern), "/")
	var b strings.Builder
	b.WriteString("^")
	for i, seg := range segs {
		switch {
		case seg == "**" && i == len(segs)-1:
			b.WriteString(".*")
		case seg == "**":
			b.WriteString("(?:[^/]+/)*")
		default:
			for _, r := range seg {
				switch r {
				case '*':
					b.WriteString("[^/]*")
				case '?':
					b.WriteString("[^/]")
				default:
					b.WriteString(regexp.QuoteMeta(string(r)))
				}
			}
			if i != len(segs)-1 {
				b.WriteString("/")
			}
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// GlobMatch walks the workspace and returns files whose path relative to the
// workspace matches the glob pattern (** supported).
func (t *FileTool) GlobMatch(pattern string) ([]string, error) {
	if err := t.checker.CheckOperation(safety.OperationRead); err != nil {
		return nil, err
	}
	re, err := globToRegex(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid glob pattern: %w", err)
	}
	root := t.checker.Workspace
	var matches []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && skipSearchDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		if !re.MatchString(filepath.ToSlash(rel)) {
			return nil
		}
		if err := t.checker.CheckPath(path); err != nil {
			return nil
		}
		matches = append(matches, path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	return matches, nil
}

// GrepOptions tunes Grep: case-insensitive matching and context lines around
// each hit (like grep -C).
type GrepOptions struct {
	IgnoreCase bool
	Context    int
}

// Grep searches file contents under root for a regex pattern, returning
// "path:lineNum:content" lines. The optional glob filter restricts which
// files are searched (same ** semantics as GlobMatch). With Context > 0,
// context lines around each hit are emitted as "path-lineNum-content" with
// "--" separators between groups (grep -nC style). Binary files and
// oversized files are skipped.
func (t *FileTool) Grep(ctx context.Context, root, pattern, globFilter string, opts GrepOptions) ([]string, error) {
	if err := t.checker.CheckOperation(safety.OperationRead); err != nil {
		return nil, err
	}
	if err := t.checker.CheckPath(root); err != nil {
		return nil, err
	}
	if opts.IgnoreCase {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid regex pattern: %w", err)
	}
	var filter *regexp.Regexp
	if globFilter != "" {
		filter, err = globToRegex(globFilter)
		if err != nil {
			return nil, fmt.Errorf("invalid glob filter: %w", err)
		}
	}
	base := t.checker.Workspace
	var results []string
	truncated := false
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && skipSearchDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if len(results) >= maxGrepMatches {
			truncated = true
			return filepath.SkipAll
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if filter != nil {
			rel, relErr := filepath.Rel(base, path)
			if relErr != nil {
				return nil
			}
			// A single-segment filter like "*.go" applies to the basename;
			// anything with a "/" in it matches the full relative path.
			matched := filter.MatchString(filepath.ToSlash(rel))
			if !matched && !strings.Contains(globFilter, "/") {
				matched = filter.MatchString(filepath.Base(path))
			}
			if !matched {
				return nil
			}
		}
		if err := t.checker.CheckPath(path); err != nil {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		// Cheap binary sniff: a NUL byte in the head of the file means skip.
		head := data
		if len(head) > 8192 {
			head = head[:8192]
		}
		if bytes.IndexByte(head, 0) >= 0 {
			return nil
		}
		lines := strings.Split(string(data), "\n")
		var hits []int
		for i, line := range lines {
			if re.MatchString(line) {
				hits = append(hits, i)
			}
		}
		if len(hits) == 0 {
			return nil
		}
		if opts.Context <= 0 {
			for _, i := range hits {
				if len(results) >= maxGrepMatches {
					truncated = true
					break
				}
				results = append(results, fmt.Sprintf("%s:%d:%s", path, i+1, strings.TrimRight(lines[i], "\r")))
			}
			return nil
		}
		results = appendGrepContext(results, path, lines, hits, opts.Context, &truncated)
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		return nil, err
	}
	if truncated {
		results = append(results, fmt.Sprintf("(results truncated at %d matches)", maxGrepMatches))
	}
	return results, nil
}

// appendGrepContext emits matched lines plus surrounding context, merging
// overlapping ranges and separating disjoint groups with "--" (grep -nC).
func appendGrepContext(results []string, path string, lines []string, hits []int, context int, truncated *bool) []string {
	type span struct{ lo, hi int }
	var spans []span
	for _, h := range hits {
		lo, hi := h-context, h+context
		if lo < 0 {
			lo = 0
		}
		if hi > len(lines)-1 {
			hi = len(lines) - 1
		}
		if n := len(spans); n > 0 && lo <= spans[n-1].hi+1 {
			spans[n-1].hi = hi
			continue
		}
		spans = append(spans, span{lo, hi})
	}
	hitSet := make(map[int]bool, len(hits))
	for _, h := range hits {
		hitSet[h] = true
	}
	firstGroup := true
	for _, s := range spans {
		if len(results) >= maxGrepMatches {
			*truncated = true
			break
		}
		if !firstGroup {
			results = append(results, "--")
		}
		firstGroup = false
		for i := s.lo; i <= s.hi; i++ {
			if len(results) >= maxGrepMatches {
				*truncated = true
				break
			}
			sep := "-"
			if hitSet[i] {
				sep = ":"
			}
			results = append(results, fmt.Sprintf("%s%s%d%s%s", path, sep, i+1, sep, strings.TrimRight(lines[i], "\r")))
		}
	}
	return results
}

// --- grep tool ---
type GrepTool struct {
	files *FileTool
}

func (t *GrepTool) Name() string { return "grep" }
func (t *GrepTool) Description() string {
	return "Search file contents with a regex pattern (ripgrep-style). Returns matching lines as path:lineNum:content; context adds surrounding lines (path-lineNum-content, groups separated by '--'). Use glob to restrict files (e.g. '*.go'). Hidden dirs, node_modules and vendor are skipped."
}
func (t *GrepTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"pattern":    {Type: "string", Description: "Regular expression to search for"},
			"path":       {Type: "string", Description: "File or directory to search in (defaults to workspace root)"},
			"glob":       {Type: "string", Description: "Glob filter for which files to search, e.g. '*.go', 'src/**/*.ts'"},
			"ignorecase": {Type: "string", Description: "Set to 'true' for case-insensitive matching"},
			"context":    {Type: "string", Description: "Lines of context to show around each match (like grep -C)"},
		},
		Required: []string{"pattern"},
	}
}
func (t *GrepTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	root := input["path"]
	if root == "" {
		root = t.files.Workspace()
	}
	opts := GrepOptions{
		IgnoreCase: input["ignorecase"] == "true",
		Context:    atoiDefault(input["context"], 0),
	}
	results, err := t.files.Grep(ctx, root, input["pattern"], input["glob"], opts)
	if err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	if len(results) == 0 {
		return ToolResult{Output: "no matches"}, nil
	}
	return ToolResult{Output: strings.Join(results, "\n")}, nil
}

// --- glob tool ---
type GlobTool struct {
	files *FileTool
}

func (t *GlobTool) Name() string { return "glob" }
func (t *GlobTool) Description() string {
	return "Find files by glob pattern relative to the workspace root. Supports '**' for any number of directories, e.g. 'src/**/*.go'. Returns matching file paths sorted."
}
func (t *GlobTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"pattern": {Type: "string", Description: "Glob pattern, e.g. '*.go', 'src/**/*.ts', 'docs/**'"},
		},
		Required: []string{"pattern"},
	}
}
func (t *GlobTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	matches, err := t.files.GlobMatch(input["pattern"])
	if err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	if len(matches) > maxGlobMatches {
		matches = matches[:maxGlobMatches]
		matches = append(matches, fmt.Sprintf("(results truncated at %d files)", maxGlobMatches))
	}
	if len(matches) == 0 {
		return ToolResult{Output: "no files found"}, nil
	}
	return ToolResult{Output: strings.Join(matches, "\n")}, nil
}
