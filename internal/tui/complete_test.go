package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tiny-code/internal/session"
)

func TestFileMentionCompletion(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "tui"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "internal", "tui", "tui.go"), []byte("package tui\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	state := session.NewState("read", "model", root)
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())

	// 输入 @tui 打开文件补全弹窗
	model.input.SetValue("@tui")
	model.refreshCompletion()
	if !model.slashOpen || model.completionKind != "file" {
		t.Fatalf("expected file popup open, kind=%q open=%v", model.completionKind, model.slashOpen)
	}
	if len(model.slashSuggestions) == 0 || !strings.Contains(model.slashSuggestions[0].Value, "internal/tui/tui.go") {
		t.Fatalf("unexpected suggestions: %+v", model.slashSuggestions)
	}

	// Tab 应用建议：@token 被替换为完整路径
	model.applyCurrentSuggestion()
	if got := model.input.Value(); got != "@internal/tui/tui.go " {
		t.Fatalf("applied input = %q", got)
	}

	// 工具词不是文件 mention
	if _, ok := model.fileSuggestions("@read"); ok {
		t.Fatal("@read should not trigger file completion")
	}
}
