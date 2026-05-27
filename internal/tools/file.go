package tools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"tiny-code/internal/safety"
)

type DiffPreview struct {
	Path string
	Diff string
}

type FileTool struct {
	checker *safety.Checker
}

func NewFileTool(checker *safety.Checker) *FileTool {
	return &FileTool{checker: checker}
}

func (t *FileTool) ReadFile(path string) (string, error) {
	if err := t.checker.CheckOperation(safety.OperationRead); err != nil {
		return "", err
	}
	if err := t.checker.CheckPath(path); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (t *FileTool) ListFiles(path string) ([]string, error) {
	if err := t.checker.CheckOperation(safety.OperationRead); err != nil {
		return nil, err
	}
	if err := t.checker.CheckPath(path); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	result := make([]string, 0, len(entries))
	for _, entry := range entries {
		result = append(result, entry.Name())
	}
	sort.Strings(result)
	return result, nil
}

func (t *FileTool) GlobFiles(pattern string) ([]string, error) {
	if err := t.checker.CheckOperation(safety.OperationRead); err != nil {
		return nil, err
	}
	matches, err := filepath.Glob(filepath.Join(t.checker.Workspace, pattern))
	if err != nil {
		return nil, err
	}
	result := make([]string, 0, len(matches))
	for _, match := range matches {
		if err := t.checker.CheckPath(match); err == nil {
			result = append(result, match)
		}
	}
	sort.Strings(result)
	return result, nil
}

func (t *FileTool) SearchText(ctx context.Context, root string, needle string, globPattern string, useRegex bool) ([]string, error) {
	_ = ctx
	if err := t.checker.CheckOperation(safety.OperationRead); err != nil {
		return nil, err
	}
	if err := t.checker.CheckPath(root); err != nil {
		return nil, err
	}

	// Compile regex pattern if requested
	var regexPat *regexp.Regexp
	if useRegex {
		regexPat, err := regexp.Compile(needle)
		if err != nil {
			return nil, fmt.Errorf("invalid regex pattern: %w", err)
		}
		_ = regexPat // used below
	}

	results := []string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		// Skip files that don't match glob pattern
		if globPattern != "" {
			base := filepath.Base(path)
			matched, matchErr := filepath.Match(globPattern, base)
			if matchErr != nil || !matched {
				return nil
			}
		}
		if err := t.checker.CheckPath(path); err != nil {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		lines := strings.Split(string(data), "\n")
		const contextLines = 3
		var fileMatches []string
		for i, line := range lines {
			matched := false
			if useRegex && regexPat != nil {
				matched = regexPat.MatchString(line)
			} else {
				matched = strings.Contains(line, needle)
			}
			if matched {
				start := i - contextLines
				if start < 0 {
					start = 0
				}
				end := i + contextLines + 1
				if end > len(lines) {
					end = len(lines)
				}
				for j := start; j < end; j++ {
					prefix := "  "
					if j == i {
						prefix = "→ "
					}
					fileMatches = append(fileMatches, fmt.Sprintf("%s%d: %s", prefix, j+1, lines[j]))
				}
				fileMatches = append(fileMatches, "")
			}
		}
		if len(fileMatches) > 0 {
			results = append(results, path)
			results = append(results, fileMatches...)
		}
		return nil
	})
	return results, err
}

func (t *FileTool) PreviewWrite(path string, content string) (DiffPreview, bool, error) {
	if err := t.checker.CheckOperation(safety.OperationWrite); err != nil {
		return DiffPreview{}, false, err
	}
	if err := t.checker.CheckPath(path); err != nil {
		return DiffPreview{}, false, err
	}
	before, err := os.ReadFile(path)
	isNew := err != nil
	return DiffPreview{Path: path, Diff: buildDiff(path, string(before), content)}, isNew, nil
}

func (t *FileTool) ApplyWrite(path string, content string) error {
	if err := t.checker.CheckOperation(safety.OperationWrite); err != nil {
		return err
	}
	if err := t.checker.CheckPath(path); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func (t *FileTool) PreviewEdit(path string, oldText string, newText string) (DiffPreview, string, error) {
	current, err := t.ReadFile(path)
	if err != nil {
		return DiffPreview{}, "", err
	}
	updated := strings.Replace(current, oldText, newText, 1)
	if current == updated {
		return DiffPreview{}, "", fmt.Errorf("target text not found")
	}
	preview, _, err := t.PreviewWrite(path, updated)
	if err != nil {
		return DiffPreview{}, "", err
	}
	return preview, updated, nil
}

func buildDiff(path string, before string, after string) string {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "--- %s\n", path)
	fmt.Fprintf(&buf, "+++ %s\n", path)
	beforeLines := strings.Split(before, "\n")
	afterLines := strings.Split(after, "\n")
	const contextLines = 3
	// Build a simple diff with line numbers and context
	for i := 0; i < len(afterLines); i++ {
		if i < len(beforeLines) && beforeLines[i] == afterLines[i] {
			continue // unchanged line, skip for brevity
		}
		// Print context lines before the change
		start := i - contextLines
		if start < 0 {
			start = 0
		}
		for ctx := start; ctx < i; ctx++ {
			if ctx < len(beforeLines) {
				fmt.Fprintf(&buf, " %d %s\n", ctx+1, beforeLines[ctx])
			}
		}
		// Print removed lines
		if i < len(beforeLines) && beforeLines[i] != afterLines[i] {
			fmt.Fprintf(&buf, "-%d %s\n", i+1, beforeLines[i])
		}
		// Print added lines
		fmt.Fprintf(&buf, "+%d %s\n", i+1, afterLines[i])
		// Print context lines after the change
		end := i + contextLines + 1
		if end > len(afterLines) {
			end = len(afterLines)
		}
		for ctx := i + 1; ctx < end; ctx++ {
			if ctx < len(beforeLines) && beforeLines[ctx] == afterLines[ctx] {
				fmt.Fprintf(&buf, " %d %s\n", ctx+1, afterLines[ctx])
			}
		}
	}
	// Handle trailing additions (lines in after that extend beyond before)
	for i := len(beforeLines); i < len(afterLines); i++ {
		fmt.Fprintf(&buf, "+%d %s\n", i+1, afterLines[i])
	}
	return buf.String()
}
