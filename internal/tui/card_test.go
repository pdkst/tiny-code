package tui

import (
	"strings"
	"testing"

	"tiny-code/internal/session"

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
	for _, want := range []string{"⚡ run_shell", "git status", "2 lines", "1.5s"} {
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
	for _, want := range []string{"⚡ run_shell", "⎿ M README.md", "╭", "╰"} {
		if !strings.Contains(expanded, want) {
			t.Errorf("expanded card missing %q:\n%s", want, expanded)
		}
	}
}

func TestToolCardCollapsedShowsExpandHint(t *testing.T) {
	output := "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8"
	card := toolCard{Name: "read_file", Output: output, Width: 60}.View()
	if !strings.Contains(card, "8 lines") {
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
	content := model.renderLines()
	row := -1
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "run_shell") {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatalf("tool card not rendered:\n%s", content)
	}
	if !strings.Contains(content, "7 lines") {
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
