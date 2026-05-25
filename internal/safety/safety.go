package safety

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

type Mode string

type Operation string

const (
	ModeRead     Mode = "read"
	ModeWrite    Mode = "write"
	ModePlan     Mode = "plan"
	ModeBypass   Mode = "bypass"
)

const (
	OperationRead    Operation = "read"
	OperationWrite   Operation = "write"
	OperationExecute Operation = "execute"
)

var ErrPermissionDenied = errors.New("permission denied")

var orderedModes = []Mode{ModeRead, ModeWrite, ModePlan, ModeBypass}

type Checker struct {
	Workspace string
	Mode      Mode
	Allowlist []string
	Denylist  []string
}

func ParseMode(value string) Mode {
	switch strings.TrimSpace(strings.ToLower(value)) {
	case "read-only", "readonly", "read":
		return ModeRead
	case "write", "writable":
		return ModeWrite
	case "plan":
		return ModePlan
	case "unrestricted", "full", "bypass":
		return ModeBypass
	default:
		return ModeRead
	}
}

func OrderedModes() []Mode {
	modes := make([]Mode, len(orderedModes))
	copy(modes, orderedModes)
	return modes
}

func NextMode(current string) Mode {
	parsed := ParseMode(current)
	for i, mode := range orderedModes {
		if mode == parsed {
			return orderedModes[(i+1)%len(orderedModes)]
		}
	}
	return ModeRead
}

func NewChecker(workspace string, mode string, allowlist, denylist []string) *Checker {
	return &Checker{Workspace: workspace, Mode: ParseMode(mode), Allowlist: allowlist, Denylist: denylist}
}

func (c *Checker) SetMode(mode Mode) {
	c.Mode = mode
}

func (c *Checker) CheckOperation(op Operation) error {
	switch c.Mode {
	case ModePlan:
		if op != OperationRead {
			return fmt.Errorf("%w: mode %s blocks %s", ErrPermissionDenied, c.Mode, op)
		}
	case ModeRead:
		if op == OperationWrite {
			return fmt.Errorf("%w: mode %s blocks %s", ErrPermissionDenied, c.Mode, op)
		}
	case ModeWrite:
		return nil
	case ModeBypass:
		return nil
	}
	return nil
}

func (c *Checker) CheckPath(path string) error {
	if c.Mode == ModeBypass {
		return nil
	}
	resolved, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve path: %w", err)
	}
	workspace := filepath.Clean(c.Workspace)
	rel, err := filepath.Rel(workspace, resolved)
	if err != nil {
		return fmt.Errorf("resolve path relation: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: path %s outside workspace %s", ErrPermissionDenied, resolved, workspace)
	}
	return nil
}

func (c *Checker) CheckShell(command string) error {
	trimmed := strings.TrimSpace(command)
	for _, blocked := range c.Denylist {
		if blocked != "" && strings.Contains(trimmed, blocked) {
			return fmt.Errorf("%w: shell command blocked by denylist", ErrPermissionDenied)
		}
	}
	if c.Mode == ModePlan {
		return fmt.Errorf("%w: mode %s blocks shell", ErrPermissionDenied, c.Mode)
	}
	if c.Mode == ModeBypass {
		return nil
	}
	for _, allowed := range c.Allowlist {
		if allowed != "" && (trimmed == allowed || strings.HasPrefix(trimmed, allowed+" ")) {
			return nil
		}
	}
	return fmt.Errorf("%w: shell command not allowlisted", ErrPermissionDenied)
}
