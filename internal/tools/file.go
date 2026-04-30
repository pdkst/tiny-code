package tools

import (
	"bytes"
	"context"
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

func (t *FileTool) SearchText(ctx context.Context, root string, needle string) ([]string, error) {
	_ = ctx
	if err := t.checker.CheckOperation(safety.OperationRead); err != nil {
		return nil, err
	}
	if err := t.checker.CheckPath(root); err != nil {
		return nil, err
	}
	results := []string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		if strings.Contains(string(data), needle) {
			results = append(results, path)
		}
		return nil
	})
	return results, err
}

func (t *FileTool) PreviewWrite(path string, content string) (DiffPreview, error) {
	if err := t.checker.CheckOperation(safety.OperationWrite); err != nil {
		return DiffPreview{}, err
	}
	if err := t.checker.CheckPath(path); err != nil {
		return DiffPreview{}, err
	}
	before, _ := os.ReadFile(path)
	return DiffPreview{Path: path, Diff: buildDiff(path, string(before), content)}, nil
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
	preview, err := t.PreviewWrite(path, updated)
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
	maxLen := len(beforeLines)
	if len(afterLines) > maxLen {
		maxLen = len(afterLines)
	}
	for i := 0; i < maxLen; i++ {
		var left string
		var right string
		if i < len(beforeLines) {
			left = beforeLines[i]
		}
		if i < len(afterLines) {
			right = afterLines[i]
		}
		if left == right {
			continue
		}
		if left != "" {
			fmt.Fprintf(&buf, "-%s\n", left)
		}
		if right != "" {
			fmt.Fprintf(&buf, "+%s\n", right)
		}
	}
	return buf.String()
}
