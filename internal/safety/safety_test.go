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

func TestParseModeDefaultRead(t *testing.T) {
	mode := ParseMode("unknown")
	if mode != ModeRead {
		t.Fatalf("expected default mode to be read, got %q", mode)
	}
}

func TestNextModeCyclesThroughModes(t *testing.T) {
	modes := OrderedModes()
	if len(modes) != 4 {
		t.Fatalf("expected 4 ordered modes, got %d", len(modes))
	}
	if modes[0] != ModeRead {
		t.Fatalf("expected first mode to be read, got %q", modes[0])
	}
	for i, mode := range modes {
		next := NextMode(string(mode))
		expected := modes[(i+1)%len(modes)]
		if next != expected {
			t.Fatalf("expected next mode for %q to be %q, got %q", mode, expected, next)
		}
	}
}
