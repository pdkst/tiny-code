package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tiny-code/internal/agent"
	"tiny-code/internal/session"
)

func TestOverlayRightReplacesCoveredColumns(t *testing.T) {
	body := "0123456789\nabcdefghij\nklmnopqrst"
	pane := "abcd\nefgh"
	got := overlayRight(body, pane, 10, 4)
	want := "012345abcd\nabcdefefgh\nklmnopqrst"
	if got != want {
		t.Fatalf("overlay mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestOverlayCenteredPlacesPaneAtOffset(t *testing.T) {
	body := "0123456789\nabcdefghij\nklmnopqrst\nqrstuvwxyz"
	pane := "ABCD\nEFGH"
	got := overlayCentered(body, pane, 10, 4, 3, 1)
	want := []string{
		"0123456789", // 顶部留出的对话行不动
		"abcABCD",    // 覆盖行：左余量 + 悬浮框行
		"klmEFGH",
		"qrstuvwxyz", // 底部留出的对话行不动
	}
	rows := strings.Split(got, "\n")
	if len(rows) != len(want) {
		t.Fatalf("expected %d rows, got %d:\n%q", len(want), len(rows), got)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Fatalf("row %d = %q, want %q", i, rows[i], want[i])
		}
	}
}

func TestOverlayRightKeepsStyledRowsVisible(t *testing.T) {
	styledRow := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render("error line here")
	body := styledRow + "\n" + "plain row"
	pane := lipgloss.NewStyle().Background(lipgloss.Color("17")).Width(4).Render("XY") +
		"\n" + lipgloss.NewStyle().Background(lipgloss.Color("17")).Width(4).Render("ZW")
	got := overlayRight(body, pane, 14, 4)
	rows := strings.Split(got, "\n")
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if !strings.Contains(rows[0], "error line") {
		t.Fatalf("styled body content lost: %q", rows[0])
	}
	if !strings.Contains(rows[0], "XY") {
		t.Fatalf("pane content missing: %q", rows[0])
	}
	for i, row := range rows {
		if w := lipgloss.Width(row); w != 14 {
			t.Fatalf("row %d width = %d, want 14: %q", i, w, row)
		}
	}
}

func TestFileToolStats(t *testing.T) {
	if got := fileToolStats("read_file", "a\nb\nc"); got != "3 行" {
		t.Fatalf("read stats = %q", got)
	}
	if got := fileToolStats("read_file", ""); got != "0 行" {
		t.Fatalf("empty read stats = %q", got)
	}
	stats := fileToolStats("write_file", "--- a.go\n+++ a.go\n 1 ctx\n-1 old\n+1 new\n+2 new2")
	if !strings.Contains(stats, "+2") || !strings.Contains(stats, "−1") {
		t.Fatalf("write stats = %q, want +2 −1", stats)
	}
}

func TestFileToolCardCompactHeaderAndExpansion(t *testing.T) {
	card := toolCard{
		Name:     "write_file",
		Input:    `{"path":"a.go","content":"x"}`,
		Output:   "--- a.go\n+++ a.go\n+1 x",
		FileView: true,
		Width:    60,
	}
	if view := card.View(); strings.Contains(view, "\n") {
		t.Fatalf("collapsed file card must be a single row, got:\n%s", view)
	} else if !strings.Contains(view, "a.go") || !strings.Contains(view, "+1") {
		t.Fatalf("card missing filename or stats: %q", view)
	}
	// File cards still expand in place like any other tool.
	card.Expanded = true
	view := card.View()
	if strings.Count(view, "\n") < 1 {
		t.Fatalf("expanded file card should show its body:\n%s", view)
	}
	if !strings.Contains(view, "+1 x") {
		t.Fatalf("expanded card missing diff body:\n%s", view)
	}
	if card.headerSplitWidth() <= 0 {
		t.Fatalf("file card should expose a filename split, got %d", card.headerSplitWidth())
	}
	if got := (toolCard{Name: "run_shell", Width: 60}).headerSplitWidth(); got != -1 {
		t.Fatalf("non-file card should have no split, got %d", got)
	}
}

func TestFilePathFromInput(t *testing.T) {
	cases := map[string]string{
		`{"path":"internal/tui/card.go"}`: "internal/tui/card.go",
		"a.go|content":                    "a.go",
		"b.go":                            "b.go",
	}
	for input, want := range cases {
		if got := filePathFromInput(input); got != want {
			t.Fatalf("filePathFromInput(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestFileViewPaneShowsContentAndDiff(t *testing.T) {
	read := newFileViewPane(session.Line{
		Type: "tool", ToolName: "read_file", ToolInput: `{"path":"a.txt"}`, ToolOutput: "hello\nworld",
	})
	read.layout(40, 10)
	read.repaint(40)
	if !strings.Contains(read.vp.View(), "hello") || !strings.Contains(read.vp.View(), "world") {
		t.Fatalf("read content missing: %q", read.vp.View())
	}

	edit := newFileViewPane(session.Line{
		Type: "tool", ToolName: "edit_file", ToolInput: `{"path":"a.txt"}`, ToolOutput: "-old\n+new",
	})
	edit.layout(40, 10)
	edit.repaint(40)
	view := edit.vp.View()
	if !strings.Contains(view, "-old") || !strings.Contains(view, "+new") {
		t.Fatalf("diff content missing: %q", view)
	}
	// Viewer opens at the top, unlike the sub-agent replay.
	if edit.vp.YOffset != 0 {
		t.Fatalf("viewer should start at top, YOffset=%d", edit.vp.YOffset)
	}
}

func TestFileToolClickOpensFloatingViewer(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{
		Name: "write_file", Input: `{"path":"a.go","content":"x"}`, Output: "--- a.go\n+++ a.go\n+1 x", Succeeded: true,
	}})
	model = updated.(Model)
	content := model.renderLines()
	row := -1
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "写入") {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("file card not rendered:\n%s", content)
	}
	updated, _ = model.Update(mouseClickAt(2, row+1))
	model = updated.(Model)
	if model.fileView == nil {
		t.Fatal("file viewer should be open after click")
	}
	if model.fileView.path != "a.go" {
		t.Fatalf("viewer path = %q, want a.go", model.fileView.path)
	}
	view := model.View()
	if !strings.Contains(view, "a.go") || !strings.Contains(view, "+1 x") {
		t.Fatal("floating viewer content missing from view")
	}
	// Second click on the filename zone closes it.
	updated, _ = model.Update(mouseClickAt(2, row+1))
	model = updated.(Model)
	if model.fileView != nil {
		t.Fatal("file viewer should be closed after second click")
	}
}

// TestFileToolClickZones verifies the split click behavior on a file tool
// card: the filename zone opens the floating viewer, the rest of the header
// (and any expanded body row) toggles the in-place expansion.
func TestFileToolClickZones(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{
		Name: "edit_file", Input: `{"path":"a.go"}`,
		Output: "--- a.go\n+++ a.go\n-1 old\n+1 new", Succeeded: true,
	}})
	model = updated.(Model)
	content := model.renderLines()
	row := -1
	split := -1
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "编辑") {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("file card not rendered:\n%s", content)
	}
	for _, tgt := range model.toggleTargets {
		if tgt.kind == "fileview" {
			split = tgt.splitX
		}
	}
	if split <= 0 {
		t.Fatalf("fileview target missing or split not set: %v", model.toggleTargets)
	}
	// Click right of the filename zone: inline expansion toggles.
	updated, _ = model.Update(mouseClickAt(split+5, row+1))
	model = updated.(Model)
	if !model.expandedTools[0] {
		t.Fatal("clicking right of the filename should expand the card in place")
	}
	if !strings.Contains(model.renderLines(), "-1 old") {
		t.Fatal("expanded card should show the diff body")
	}
	// Expanded body rows collapse on click.
	bodyRow := row + 1
	updated, _ = model.Update(mouseClickAt(2, bodyRow+1))
	model = updated.(Model)
	if model.expandedTools[0] {
		t.Fatal("clicking an expanded body row should collapse the card")
	}
	// Clicking the filename zone still opens the viewer.
	updated, _ = model.Update(mouseClickAt(2, row+1))
	model = updated.(Model)
	if model.fileView == nil || model.expandedTools[0] {
		t.Fatalf("filename click should open the viewer, fileView=%v expanded=%v",
			model.fileView, model.expandedTools[0])
	}
}

func TestFileViewerAndSubPaneAreExclusive(t *testing.T) {
	model := newTestModel(t)
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"scan"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"done"`)))
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{Name: "sub_agent", Input: `{"task":"scan"}`, Output: "r", SubAgentID: "sub-1"}})
	model = updated.(Model)

	// Open the file viewer, then click the sub_agent card.
	model.appendLine(session.Line{
		Type: "tool", ToolName: "read_file", ToolInput: `{"path":"a.txt"}`, ToolOutput: "data",
	})
	model.openFileView(len(model.manager.CurrentLines()) - 1)
	if model.fileView == nil {
		t.Fatal("viewer should be open")
	}
	model.toggleSubPane("sub-1")
	if model.fileView != nil || model.activeSub != "sub-1" {
		t.Fatalf("sub pane should replace viewer: fileView=%v activeSub=%q", model.fileView, model.activeSub)
	}
	// And the other way around.
	model.openFileView(len(model.manager.CurrentLines()) - 1)
	if model.activeSub != "" || model.fileView == nil {
		t.Fatalf("viewer should replace sub pane: activeSub=%q", model.activeSub)
	}
}

func TestEscClosesFloatingPanes(t *testing.T) {
	model := newTestModel(t)
	model.appendLine(session.Line{
		Type: "tool", ToolName: "read_file", ToolInput: `{"path":"a.txt"}`, ToolOutput: "data",
	})
	model.openFileView(len(model.manager.CurrentLines()) - 1)
	if !model.floatOpen() {
		t.Fatal("viewer should be open")
	}
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	model = updated.(Model)
	if model.floatOpen() {
		t.Fatal("esc should close the viewer")
	}
}

func TestOpenViewerKeepsScrollPosition(t *testing.T) {
	model := newTestModel(t)
	for i := 0; i < 60; i++ {
		model.appendLine(session.Line{Type: "assistant", Content: "filler line"})
	}
	model.appendLine(session.Line{
		Type: "tool", ToolName: "read_file", ToolInput: `{"path":"a.txt"}`, ToolOutput: "data",
	})
	model.viewport.GotoBottom()
	model.viewport.LineUp(3)
	want := model.viewport.YOffset
	model.openFileView(len(model.manager.CurrentLines()) - 1)
	if model.viewport.YOffset != want {
		t.Fatalf("opening viewer must not scroll the chat: got %d want %d", model.viewport.YOffset, want)
	}
	model.closeFloatPanes()
	if model.viewport.YOffset != want {
		t.Fatalf("closing viewer must not scroll the chat: got %d want %d", model.viewport.YOffset, want)
	}
}
