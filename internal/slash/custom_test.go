package slash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadCustomCommandsAndArguments(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)

	write := func(path, content string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(workspace, ".litecode", "commands", "zzexplain.md"),
		"---\ndescription: 解释指定代码\n---\n请解释以下代码：$ARGUMENTS")
	write(filepath.Join(home, ".litecode", "commands", "zzexplain.md"),
		"---\ndescription: user version\n---\nuser template")
	write(filepath.Join(home, ".litecode", "commands", "zzgreet.md"), "你好 $ARGUMENTS")

	if n := LoadCustomCommands(workspace); n < 2 {
		t.Fatalf("expected at least 2 custom commands, got %d", n)
	}

	// Project shadows user on the same name.
	result := Handle("/zzexplain main.go", "read")
	if !result.Handled || result.Action != ActionSubmitPrompt {
		t.Fatalf("custom command not handled: %+v", result)
	}
	if !strings.Contains(result.Data, "请解释以下代码：main.go") {
		t.Fatalf("$ARGUMENTS not substituted: %q", result.Data)
	}

	// Bare custom command without args still renders the template.
	result = Handle("/zzgreet", "read")
	if !result.Handled || !strings.Contains(result.Data, "你好 $ARGUMENTS") {
		t.Fatalf("bare custom command: %+v", result)
	}
}

func TestRegisterPromptSkipsBuiltins(t *testing.T) {
	cmd := &PromptCommand{name: "/help", template: "override"}
	if defaultRegistry.RegisterPrompt(cmd) {
		t.Fatal("custom commands must not shadow built-ins")
	}
}
