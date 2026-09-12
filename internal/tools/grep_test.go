package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tiny-code/internal/safety"
)

func newSearchFixture(t *testing.T) (*FileTool, string) {
	t.Helper()
	root := t.TempDir()
	tool := NewFileTool(safety.NewChecker(root, "write", nil, nil))
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"hello\")\n}\n")
	write("internal/util/util.go", "package util\n\n// TODO: refactor this\nfunc Helper() {}\n")
	write("docs/readme.md", "# Docs\n\nTODO: write more docs\n")
	write(".hidden/secret.go", "package hidden\n")
	write("node_modules/dep/index.js", "TODO: not searched\n")
	return tool, root
}

func TestGlobMatchSupportsDoubleStar(t *testing.T) {
	tool, _ := newSearchFixture(t)

	matches, err := tool.GlobMatch("**/*.go")
	if err != nil {
		t.Fatalf("GlobMatch error: %v", err)
	}
	joined := strings.Join(matches, "\n")
	for _, want := range []string{"main.go", "internal/util/util.go"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected match %q missing from:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, ".hidden") || strings.Contains(joined, "node_modules") {
		t.Errorf("hidden/dependency dirs should be skipped:\n%s", joined)
	}

	sub, err := tool.GlobMatch("internal/**/*.go")
	if err != nil {
		t.Fatalf("GlobMatch error: %v", err)
	}
	if len(sub) != 1 || !strings.HasSuffix(sub[0], "util.go") {
		t.Errorf("internal/**/*.go should match only util.go, got %v", sub)
	}

	md, err := tool.GlobMatch("docs/*")
	if err != nil {
		t.Fatalf("GlobMatch error: %v", err)
	}
	if len(md) != 1 || !strings.HasSuffix(md[0], "readme.md") {
		t.Errorf("docs/* should match readme.md, got %v", md)
	}
}

func TestGrepReturnsLineNumbersAndRespectsGlob(t *testing.T) {
	tool, root := newSearchFixture(t)

	results, err := tool.Grep(context.Background(), root, `TODO`, "", GrepOptions{})
	if err != nil {
		t.Fatalf("Grep error: %v", err)
	}
	joined := strings.Join(results, "\n")
	if !strings.Contains(joined, "internal/util/util.go:3:// TODO: refactor this") {
		t.Errorf("expected util.go line 3 match, got:\n%s", joined)
	}
	if !strings.Contains(joined, "docs/readme.md:3:TODO: write more docs") {
		t.Errorf("expected readme.md line 3 match, got:\n%s", joined)
	}
	if strings.Contains(joined, "node_modules") || strings.Contains(joined, ".hidden") {
		t.Errorf("hidden/dependency dirs should be skipped:\n%s", joined)
	}

	goOnly, err := tool.Grep(context.Background(), root, `TODO`, "*.go", GrepOptions{})
	if err != nil {
		t.Fatalf("Grep error: %v", err)
	}
	if len(goOnly) != 1 || !strings.Contains(goOnly[0], "util.go") {
		t.Errorf("glob filter *.go should keep only util.go, got %v", goOnly)
	}
}

func TestGrepInvalidPatternFailsTool(t *testing.T) {
	tool, root := newSearchFixture(t)
	if _, err := tool.Grep(context.Background(), root, `[unclosed`, "", GrepOptions{}); err == nil {
		t.Fatal("invalid regex should return an error")
	}
	grep := &GrepTool{files: tool}
	res, err := grep.Execute(context.Background(), map[string]string{"pattern": "[unclosed"})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if !res.Failed {
		t.Errorf("invalid regex should mark result failed, got %q", res.Output)
	}
}

func TestGrepToolNoMatchesAndGlobToolOutput(t *testing.T) {
	tool, _ := newSearchFixture(t)

	grep := &GrepTool{files: tool}
	res, err := grep.Execute(context.Background(), map[string]string{"pattern": "nonexistent-needle-xyz"})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if res.Output != "no matches" || res.Failed {
		t.Fatalf("expected 'no matches', got %q failed=%v", res.Output, res.Failed)
	}

	glob := &GlobTool{files: tool}
	res, err = glob.Execute(context.Background(), map[string]string{"pattern": "**/*.md"})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if !strings.HasSuffix(res.Output, "readme.md") {
		t.Fatalf("expected readme.md in glob output, got %q", res.Output)
	}
	res, err = glob.Execute(context.Background(), map[string]string{"pattern": "**/*.nope"})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if res.Output != "no files found" || res.Failed {
		t.Fatalf("expected 'no files found', got %q failed=%v", res.Output, res.Failed)
	}
}

func TestGlobToRegexSemantics(t *testing.T) {
	cases := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"*.go", "main.go", true},
		{"*.go", "a/b/main.go", false},
		{"**/*.go", "a/b/main.go", true},
		{"**/*.go", "main.go", true},
		{"src/**/*.ts", "src/x/y/a.ts", true},
		{"src/**/*.ts", "src/a.ts", true},
		{"src/**/*.ts", "other/a.ts", false},
		{"docs/**", "docs/a/b.md", true},
		{"a?c.txt", "abc.txt", true},
		{"a?c.txt", "abbc.txt", false},
	}
	for _, c := range cases {
		re, err := globToRegex(c.pattern)
		if err != nil {
			t.Fatalf("globToRegex(%q) error: %v", c.pattern, err)
		}
		if got := re.MatchString(c.path); got != c.want {
			t.Errorf("globToRegex(%q).MatchString(%q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}
