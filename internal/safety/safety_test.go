package safety

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestCheckPathBlocksSiblingPrefixEscape(t *testing.T) {
	root := t.TempDir()
	checker := NewChecker(root, "write", nil, nil)
	outside := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-escape", "file.txt")
	if err := checker.CheckPath(outside); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected permission denied, got %v", err)
	}
}

func TestCheckShellHonorsAllowAndDeny(t *testing.T) {
	checker := NewChecker(t.TempDir(), "write", []string{"echo"}, []string{"rm -rf"})
	if err := checker.CheckShell("echo hello"); err != nil {
		t.Fatalf("expected allowlisted command to pass: %v", err)
	}
	if err := checker.CheckShell("rm -rf /tmp/x"); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected denylisted command to fail, got %v", err)
	}
}
