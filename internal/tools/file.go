package tools

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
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
		name := entry.Name()
		if entry.IsDir() {
			name += "/"
		}
		result = append(result, name)
	}
	sort.Strings(result)
	return result, nil
}

// ReadFileRange reads a slice of a file's lines (1-based, inclusive). When
// limit is 0 it reads to the end. The returned content carries cat -n style
// line numbers prefixed by a header with the total line count, so the model
// can page through large files without flooding its context.
func (t *FileTool) ReadFileRange(path string, offset, limit int) (string, error) {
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
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if offset < 1 {
		offset = 1
	}
	start := offset - 1
	if start >= len(lines) {
		return fmt.Sprintf("(no content: file has %d lines, offset %d is past the end)", len(lines), offset), nil
	}
	end := len(lines)
	if limit > 0 && start+limit < end {
		end = start + limit
	}
	var b strings.Builder
	fmt.Fprintf(&b, "(%s: %d lines total, showing %d-%d)\n", path, len(lines), start+1, end)
	for i := start; i < end; i++ {
		fmt.Fprintf(&b, "%6d\t%s\n", i+1, lines[i])
	}
	return b.String(), nil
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

// PreviewEdit replaces occurrences of oldText; replaceAll swaps every
// occurrence, otherwise only the first. It fails when nothing matched.
func (t *FileTool) PreviewEdit(path string, oldText string, newText string, replaceAll bool) (DiffPreview, string, error) {
	current, err := t.ReadFile(path)
	if err != nil {
		return DiffPreview{}, "", err
	}
	n := 1
	if replaceAll {
		n = -1
	}
	updated := strings.Replace(current, oldText, newText, n)
	if current == updated {
		return DiffPreview{}, "", fmt.Errorf("target text not found")
	}
	preview, _, err := t.PreviewWrite(path, updated)
	if err != nil {
		return DiffPreview{}, "", err
	}
	return preview, updated, nil
}

// Mkdir creates a directory (and parents) inside the workspace.
func (t *FileTool) Mkdir(path string) error {
	if err := t.checker.CheckOperation(safety.OperationWrite); err != nil {
		return err
	}
	if err := t.checker.CheckPath(path); err != nil {
		return err
	}
	return os.MkdirAll(path, 0o755)
}

// Move renames or moves src to dst within the workspace.
func (t *FileTool) Move(src, dst string) error {
	if err := t.checker.CheckOperation(safety.OperationWrite); err != nil {
		return err
	}
	if err := t.checker.CheckPath(src); err != nil {
		return err
	}
	if err := t.checker.CheckPath(dst); err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("destination already exists: %s", dst)
	}
	return os.Rename(src, dst)
}

// Delete removes a single file (directories are refused; use run_shell for
// those so the operation goes through shell confirmation).
func (t *FileTool) Delete(path string) error {
	if err := t.checker.CheckOperation(safety.OperationWrite); err != nil {
		return err
	}
	if err := t.checker.CheckPath(path); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("refusing to delete a directory: %s (use run_shell)", path)
	}
	return os.Remove(path)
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
