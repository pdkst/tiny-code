package tui

import (
	"strings"
	"testing"
	"time"

	"tinycode/internal/session"

	tea "github.com/charmbracelet/bubbletea"
)

func TestToolCardRendersHeaderAndBody(t *testing.T) {
	card := toolCard{
		Name:     "run_shell",
		Input:    `{"command":"git status"}`,
		Output:   "M README.md\n?? demo.txt",
		Duration: "1.523s",
		Width:    60,
	}.View()
	// Collapsed: borderless header row only; results stay hidden.
	for _, want := range []string{"⚡ 终端", "git status", "2 行", "1.5s"} {
		if !strings.Contains(card, want) {
			t.Errorf("card missing %q:\n%s", want, card)
		}
	}
	for _, unwanted := range []string{"╭", "⎿", "M README.md"} {
		if strings.Contains(card, unwanted) {
			t.Errorf("collapsed card should not contain %q:\n%s", unwanted, card)
		}
	}
	expanded := toolCard{
		Name:     "run_shell",
		Input:    `{"command":"git status"}`,
		Output:   "M README.md\n?? demo.txt",
		Duration: "1.523s",
		Expanded: true,
		Width:    60,
	}.View()
	for _, want := range []string{"⚡ 终端", "⎿ M README.md", "╭", "╰"} {
		if !strings.Contains(expanded, want) {
			t.Errorf("expanded card missing %q:\n%s", want, expanded)
		}
	}
}

func TestToolCardCollapsedShowsExpandHint(t *testing.T) {
	output := "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8"
	card := toolCard{Name: "read_file", Output: output, Width: 60}.View()
	if !strings.Contains(card, "8 行") {
		t.Errorf("collapsed card should show hidden-line count:\n%s", card)
	}
	if strings.Contains(card, "l7") || strings.Contains(card, "l1") {
		t.Errorf("collapsed card should hide all output lines:\n%s", card)
	}
	expanded := toolCard{Name: "read_file", Output: output, Expanded: true, Width: 60}.View()
	if !strings.Contains(expanded, "l8") {
		t.Errorf("expanded card should show all output:\n%s", expanded)
	}
	if !strings.Contains(expanded, "▾") {
		t.Errorf("expanded card should show collapse chevron:\n%s", expanded)
	}
}

func TestToolCardFailedStyleAndStatus(t *testing.T) {
	card := toolCard{Name: "run_shell", Output: "boom", Failed: true, Width: 40}.View()
	if !strings.Contains(card, "✕") {
		t.Errorf("failed card should show ✕ status:\n%s", card)
	}
}

// TestToolCardDurationSitsAtSummaryEnd verifies the header layout: the
// execution duration belongs to the left summary ("消息末尾"), and the header
// stays compact on the left without middle-dot leader separators.
func TestToolCardDurationSitsAtSummaryEnd(t *testing.T) {
	card := toolCard{
		Name: "run_shell", Input: `{"command":"git status"}`,
		Output: "M README.md", Duration: "1.523s", Width: 60,
	}.View()
	dur := strings.Index(card, "1.5s")
	if dur < 0 {
		t.Fatalf("duration missing from card:\n%s", card)
	}
	if strings.Contains(card, "···") || strings.Contains(card, "· ") {
		t.Fatalf("card header must not use middle-dot separators:\n%s", card)
	}
	running := toolCard{
		Name: "sub_agent", Input: `{"task":"scan"}`,
		Running: true, Elapsed: 5 * time.Second, Width: 60,
	}.View()
	if !strings.Contains(running, "⟳ 运行中") || !strings.Contains(running, "5s") {
		t.Fatalf("running card should keep status and elapsed:\n%s", running)
	}
	if strings.Contains(running, "运行中 5s") {
		t.Fatalf("elapsed should move left of the status:\n%s", running)
	}
}

// TestSubAgentCardGetsFrame verifies sub_agent cards render inside a rounded
// frame (collapsed too) while plain tool cards stay borderless.
func TestSubAgentCardGetsFrame(t *testing.T) {
	card := toolCard{Name: "sub_agent", Input: `{"task":"scan"}`, Output: "done", Width: 60}.View()
	for _, want := range []string{"╭", "╰", "◈ 子任务", "scan"} {
		if !strings.Contains(card, want) {
			t.Fatalf("sub_agent card missing %q:\n%s", want, card)
		}
	}
	if strings.Contains(card, "done") {
		t.Fatalf("collapsed sub_agent card should hide output:\n%s", card)
	}
	running := toolCard{Name: "sub_agent", Input: `{"task":"scan"}`, Running: true, Width: 60}.View()
	if !strings.Contains(running, "╭") || !strings.Contains(running, "⟳ 运行中") {
		t.Fatalf("running sub_agent card should be framed too:\n%s", running)
	}
	if plain := (toolCard{Name: "grep", Input: `{"pattern":"x"}`, Output: "y", Width: 60}.View()); strings.Contains(plain, "╭") {
		t.Fatalf("plain tool card should stay borderless:\n%s", plain)
	}
}

func TestFileCardShowsPathAndStats(t *testing.T) {
	diff := "--- a/demo.txt\n+++ b/demo.txt\n-old line\n+new line\n+another"
	card := fileCard{Path: "demo.txt", Diff: diff, Width: 60}.View()
	for _, want := range []string{"✎ demo.txt", "+2", "−1"} {
		if !strings.Contains(card, want) {
			t.Errorf("collapsed file card missing %q:\n%s", want, card)
		}
	}
	if strings.Contains(card, "-old line") || strings.Contains(card, "╭") {
		t.Errorf("collapsed file card should hide the diff and have no border:\n%s", card)
	}
	expanded := fileCard{Path: "demo.txt", Diff: diff, Expanded: true, Width: 60}.View()
	for _, want := range []string{"✎ demo.txt", "-old line", "╭", "╰"} {
		if !strings.Contains(expanded, want) {
			t.Errorf("expanded file card missing %q:\n%s", want, expanded)
		}
	}
}

func TestPendingLineRendersAsFileCard(t *testing.T) {
	model := newTestModel(t)
	model.appendLine(session.Line{Type: "pending", Content: "--- demo\n+++ demo\n-up\n+updated"})
	content := model.renderLines()
	if !strings.Contains(content, "✎ demo") || !strings.Contains(content, "+1") {
		t.Fatalf("pending line should render as file card:\n%s", content)
	}
}

func TestToolCardClickTogglesExpansion(t *testing.T) {
	model := newTestModel(t)
	model.appendLine(session.Line{
		Type:       "tool",
		ToolName:   "run_shell",
		ToolInput:  `{"command":"ls"}`,
		ToolOutput: "l1\nl2\nl3\nl4\nl5\nl6\nl7",
	})
	expandAllProcessFolds(&model)
	content := model.renderLines()
	row := -1
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "终端") {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatalf("tool card not rendered:\n%s", content)
	}
	if !strings.Contains(content, "7 行") {
		t.Fatalf("collapsed card should hide tail lines:\n%s", content)
	}
	updated, _ := model.Update(mouseClickAt(2, row+1))
	model = updated.(Model)
	if !model.expandedTools[0] {
		t.Fatal("clicking the card should expand tool output")
	}
	if !strings.Contains(model.renderLines(), "l7") {
		t.Fatalf("expanded card should show all lines:\n%s", model.renderLines())
	}
}

func mouseClickAt(x, y int) tea.MouseMsg {
	return tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: x, Y: y}
}

func TestEmptySessionShowsStartupPage(t *testing.T) {
	model := newTestModel(t)
	content := model.renderLines()
	for _, want := range []string{"▀█▀ █ █▄ █", "本地 AI 编码搭档", "快速开始", "/help", "查看全部命令", "Enter 发送"} {
		if !strings.Contains(content, want) {
			t.Fatalf("startup page missing %q:\n%s", want, content)
		}
	}
	// 第一条消息落盘后启动页被会话流替换。
	model.appendLine(session.Line{Type: "assistant", Content: "你好"})
	content = model.renderLines()
	if strings.Contains(content, "快速开始") {
		t.Fatalf("startup page should disappear once the conversation starts:\n%s", content)
	}
}
