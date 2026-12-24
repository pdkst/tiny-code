package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"tinycode/internal/session"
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

func TestSkillMentionCompletion(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	writeSkill := func(name, desc, body string) {
		dir := filepath.Join(root, ".tinycode", "skills", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		content := "---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSkill("pdf-export", "把文档导出为 PDF", "导出步骤")
	writeSkill("code-review", "代码评审清单", "评审步骤")

	state := session.NewState("read", "model", root)
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())

	// 输入 $ 打开技能补全弹窗并按前缀过滤
	model.input.SetValue("$pd")
	model.refreshCompletion()
	if !model.slashOpen || model.completionKind != "skill" {
		t.Fatalf("expected skill popup open, kind=%q open=%v", model.completionKind, model.slashOpen)
	}
	if len(model.slashSuggestions) != 1 || model.slashSuggestions[0].Value != "pdf-export" {
		t.Fatalf("unexpected suggestions: %+v", model.slashSuggestions)
	}
	if row := model.slashSuggestions[0]; row.Display != "$pdf-export" || row.Description != "把文档导出为 PDF" {
		t.Fatalf("unexpected suggestion display: %+v", row)
	}
	if !strings.Contains(model.slashRender, "pdf-export") || !strings.Contains(model.slashRender, "把文档导出为 PDF") {
		t.Fatalf("popup render missing skill info: %q", model.slashRender)
	}

	// 选中后插入 $name 并跟空格
	model.applyCurrentSuggestion()
	if got := model.input.Value(); got != "$pdf-export " {
		t.Fatalf("applied input = %q", got)
	}
	if model.slashOpen {
		t.Fatal("popup should close after applying skill")
	}

	// 中文输入法下的 ¥ 同样触发并保留 ¥ 符号
	model.input.SetValue("帮我 ¥co")
	model.refreshCompletion()
	if !model.slashOpen || model.completionKind != "skill" || len(model.slashSuggestions) != 1 {
		t.Fatalf("expected ¥ skill popup with one match, open=%v kind=%q suggestions=%+v", model.slashOpen, model.completionKind, model.slashSuggestions)
	}
	if model.slashSuggestions[0].Value != "code-review" {
		t.Fatalf("unexpected suggestion: %+v", model.slashSuggestions[0])
	}
	model.applyCurrentSuggestion()
	if got := model.input.Value(); got != "帮我 ¥code-review " {
		t.Fatalf("applied input = %q", got)
	}

	// 没有匹配技能时关闭弹窗（金额等普通文本不受影响）
	model.input.SetValue("价格 $100")
	model.refreshCompletion()
	if model.slashOpen {
		t.Fatalf("$100 should not open skill popup: kind=%q", model.completionKind)
	}
}

func TestSkillCompletionEnterOnlyFillsInput(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	dir := filepath.Join(root, ".tinycode", "skills", "pdf-export")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: pdf-export\ndescription: 导出 PDF\n---\n步骤\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manager := newStubManager()
	state := session.NewState("read", "model", root)
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	model.input.SetValue("$pd")
	model.refreshCompletion()
	if !model.slashOpen {
		t.Fatal("expected skill popup open")
	}
	// First Enter writes the skill mention into the input, doesn't send.
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(Model)
	if got := model.input.Value(); got != "$pdf-export " {
		t.Fatalf("input after Enter = %q", got)
	}
	if len(manager.CurrentLines()) != 0 {
		t.Fatalf("first Enter must not send: %+v", manager.CurrentLines())
	}
	if model.slashOpen {
		t.Fatal("popup should close after committing suggestion")
	}
	// User can keep typing, then a second Enter sends the completed message.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("处理一下")})
	model = updated.(Model)
	if got := model.input.Value(); got != "$pdf-export 处理一下" {
		t.Fatalf("typed continuation = %q", got)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(Model)
	lines := manager.CurrentLines()
	if len(lines) != 1 || lines[0].Type != "user" || lines[0].Content != "$pdf-export 处理一下" {
		t.Fatalf("second Enter should send: %+v", lines)
	}
}

// TestSlashCompletionScrollsWithSelection verifies that moving the selection
// past the popup's visible rows scrolls the menu window instead of letting the
// cursor run off-screen.
func TestSlashCompletionScrollsWithSelection(t *testing.T) {
	state := session.NewState("read", "model", t.TempDir())
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())
	model.input.SetValue("/")
	model.refreshCompletion()
	if !model.slashOpen || len(model.slashSuggestions) <= maxSuggestions {
		t.Fatalf("expected more than %d slash suggestions, got %d", maxSuggestions, len(model.slashSuggestions))
	}
	steps := maxSuggestions + 2
	for i := 0; i < steps; i++ {
		updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyDown})
		model = updated.(Model)
	}
	if model.slashIndex != steps {
		t.Fatalf("slashIndex = %d, want %d", model.slashIndex, steps)
	}
	rows := strings.Split(model.slashRender, "\n")
	if len(rows) != maxSuggestions {
		t.Fatalf("popup rows = %d, want %d", len(rows), maxSuggestions)
	}
	start := model.slashIndex - maxSuggestions + 1
	if !strings.Contains(rows[0], model.slashSuggestions[start].Display) {
		t.Fatalf("window should start at suggestion %d:\n%s", start, model.slashRender)
	}
	sel := model.slashSuggestions[model.slashIndex]
	if !strings.Contains(rows[len(rows)-1], sel.Display) || !strings.Contains(rows[len(rows)-1], ">") {
		t.Fatalf("selected suggestion should stay visible at the bottom row:\n%s", model.slashRender)
	}
	if strings.Contains(model.slashRender, model.slashSuggestions[0].Display) {
		t.Fatalf("scrolled-out first suggestion should no longer be rendered:\n%s", model.slashRender)
	}
	// 一直按上键回到第一项时窗口也回到顶部。
	for i := 0; i < steps; i++ {
		updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyUp})
		model = updated.(Model)
	}
	if model.slashIndex != 0 || !strings.Contains(model.slashRender, model.slashSuggestions[0].Display) {
		t.Fatalf("window should return to top on up arrow:\n%s", model.slashRender)
	}
}

func TestSkillMentionBackspaceDeletesTokenAtomically(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	dir := filepath.Join(root, ".tinycode", "skills", "demo-skill")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: demo-skill\ndescription: demo\n---\nbody\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	state := session.NewState("read", "model", root)
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())

	// Backspace right after the trailing space removes "$demo-skill " as one element.
	model.input.SetValue("看看 $demo-skill ")
	model.input.CursorEnd()
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	model = updated.(Model)
	if got := model.input.Value(); got != "看看 " {
		t.Fatalf("after atomic backspace input = %q", got)
	}

	// Backspace inside the token removes the whole token too.
	model.input.SetValue("$demo-skill ok")
	model.input.SetCursor(4)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	model = updated.(Model)
	if got := model.input.Value(); got != " ok" {
		t.Fatalf("inside-token backspace input = %q", got)
	}

	// Unknown $token is still regular text and deletes one rune at a time.
	model.input.SetValue("$100")
	model.input.CursorEnd()
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	model = updated.(Model)
	if got := model.input.Value(); got != "$10" {
		t.Fatalf("unknown token backspace input = %q", got)
	}
}

func TestSkillMentionCursorMovesAcrossToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	dir := filepath.Join(root, ".tinycode", "skills", "demo-skill")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: demo-skill\ndescription: demo\n---\nbody\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	state := session.NewState("read", "model", root)
	model := NewModel(context.Background(), stubRunner{}, newStubManager(), noopStore{}, &testApplier{}, state, testConfig())

	// Value: "前 $demo-skill 后" — token spans runes [2,13).
	model.input.SetValue("前 $demo-skill 后")
	model.input.SetCursor(13)
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyLeft})
	model = updated.(Model)
	if got := model.input.Position(); got != 2 {
		t.Fatalf("left across skill token = %d", got)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRight})
	model = updated.(Model)
	if got := model.input.Position(); got != 13 {
		t.Fatalf("right across skill token = %d", got)
	}
	if rendered := model.renderInputView(); !strings.Contains(rendered, "$demo-skill") {
		t.Fatalf("input view should keep skill token visible: %q", rendered)
	}
}
