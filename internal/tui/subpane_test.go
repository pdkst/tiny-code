package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"tiny-code/internal/agent"
	"tiny-code/internal/session"
)

func newTestModel(t *testing.T) Model {
	t.Helper()
	manager := newStubManager()
	state := session.NewState("read", "test-model", t.TempDir())
	model := NewModel(context.Background(), stubRunner{}, manager, noopStore{}, &testApplier{}, state, testConfig())
	model.applyWindowSizeForTest()
	return model
}

// applyWindowSizeForTest simulates a terminal resize so viewports are laid out.
func (m *Model) applyWindowSizeForTest() {
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	*m = updated.(Model)
}

func subEventJSON(fields string) string {
	return `{"id":"sub-1",` + fields + `}`
}

func TestSubAgentEventStreamBuildsPane(t *testing.T) {
	model := newTestModel(t)
	events := []string{
		subEventJSON(`"kind":"start","task":"find the bug"`),
		subEventJSON(`"kind":"thinking","text":"scanning files"`),
		subEventJSON(`"kind":"text","text":"found it"`),
		subEventJSON(`"kind":"tool","toolName":"read_file","toolInput":"{\"path\":\"a.go\"}","toolOutput":"contents"`),
		subEventJSON(`"kind":"done"`),
	}
	for _, ev := range events {
		updated, _ := model.Update(outputMsg("\x00subagent:" + ev))
		model = updated.(Model)
	}
	pane := model.subPanes["sub-1"]
	if pane == nil {
		t.Fatal("expected pane sub-1 to be created")
	}
	if pane.running {
		t.Fatal("pane should be done after done event")
	}
	var kinds []string
	for _, l := range pane.lines {
		kinds = append(kinds, l.Type)
	}
	joined := strings.Join(kinds, ",")
	// tool event finalizes streaming text into an assistant line first
	if joined != "user,assistant,tool" {
		t.Fatalf("unexpected pane line sequence: %s", joined)
	}
	if pane.lines[0].Content != "find the bug" {
		t.Fatalf("pane task not recorded: %q", pane.lines[0].Content)
	}
}

func TestSubAgentToolLineClickOpensPane(t *testing.T) {
	model := newTestModel(t)
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"scan"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"done"`)))
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{Name: "sub_agent", Input: `{"task":"scan"}`, Output: "report", SubAgentID: "sub-1"}})
	model = updated.(Model)

	// The sub_agent tool line must be registered as clickable.
	lineIdx := len(model.manager.CurrentLines()) - 1
	if got := model.subAgentByLine[lineIdx]; got != "sub-1" {
		t.Fatalf("sub_agent line not linked, got %q", got)
	}
	var clickRow int
	found := false
	for i, l := range strings.Split(model.renderLines(), "\n") {
		_ = i
		if strings.Contains(l, "sub_agent") {
			found = true
			clickRow = i
		}
	}
	if !found {
		t.Fatal("sub_agent line not rendered")
	}
	updated, _ = model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 2, Y: clickRow + 1})
	model = updated.(Model)
	if model.activeSub != "sub-1" {
		t.Fatalf("pane should be open, activeSub=%q", model.activeSub)
	}
	view := model.View()
	if !strings.Contains(view, "sub-agent: scan") {
		t.Fatal("sub-agent pane not rendered in view")
	}
	// Clicking again closes the pane.
	updated, _ = model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 2, Y: clickRow + 1})
	model = updated.(Model)
	if model.activeSub != "" || strings.Contains(model.View(), "sub-agent: scan") {
		t.Fatal("pane should be closed after second click")
	}
}

func TestSeparatorsBetweenTurns(t *testing.T) {
	model := newTestModel(t)
	model.appendLine(session.Line{Type: "user", Content: "hello"})
	model.appendLine(session.Line{Type: "assistant", Content: "hi"})
	model.appendLine(session.Line{Type: "user", Content: "again"})
	content := model.renderLines()
	if got := strings.Count(content, "─"); got < 4 {
		t.Fatalf("expected turn separators, got %d dash chars:\n%s", got, content)
	}
	if !strings.Contains(content, "hello") || !strings.Contains(content, "again") {
		t.Fatal("content missing")
	}
}

func TestMouseWheelScrollsViewport(t *testing.T) {
	model := newTestModel(t)
	for i := 0; i < 60; i++ {
		model.appendLine(session.Line{Type: "assistant", Content: strings.Repeat("line ", 3)})
	}
	model.viewport.GotoBottom()
	before := model.viewport.YOffset
	if before == 0 {
		t.Fatal("expected to be scrolled to bottom of long history")
	}
	updated, _ := model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp, X: 10, Y: 5})
	model = updated.(Model)
	if model.viewport.YOffset >= before {
		t.Fatalf("wheel up should scroll history: before=%d after=%d", before, model.viewport.YOffset)
	}
	updated, _ = model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown, X: 10, Y: 5})
	model = updated.(Model)
	if model.viewport.YOffset <= before-3 {
		t.Fatalf("wheel down should scroll back down: %d", model.viewport.YOffset)
	}
}

func TestPageKeysScrollViewport(t *testing.T) {
	model := newTestModel(t)
	for i := 0; i < 60; i++ {
		model.appendLine(session.Line{Type: "assistant", Content: "filler line"})
	}
	model.viewport.GotoBottom()
	bottom := model.viewport.YOffset
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	model = updated.(Model)
	if model.viewport.YOffset >= bottom {
		t.Fatalf("PgUp should scroll up: %d", model.viewport.YOffset)
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	model = updated.(Model)
	if model.viewport.YOffset < bottom {
		t.Fatalf("PgDown should scroll back down: %d != %d", model.viewport.YOffset, bottom)
	}
}

// TestPaneToggleKeepsScrollPosition reproduces clicking a historical sub_agent
// card while scrolled up: opening/closing the pane must not jump to bottom.
func TestPaneToggleKeepsScrollPosition(t *testing.T) {
	model := newTestModel(t)
	// Long history so the viewport actually scrolls.
	for i := 0; i < 60; i++ {
		model.appendLine(session.Line{Type: "assistant", Content: "filler line"})
	}
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"scan"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"done"`)))
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{Name: "sub_agent", Input: `{"task":"scan"}`, Output: "report", SubAgentID: "sub-1"}})
	model = updated.(Model)
	// The collapsed card is a single row; add a trailing line so scrolling up
	// one line keeps the card itself on screen.
	model.appendLine(session.Line{Type: "assistant", Content: "trailing line"})
	content := model.renderLines()
	row := -1
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "sub_agent") {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("sub_agent card not rendered:\n%s", content)
	}
	// Scroll up a few lines but keep the sub_agent card in view, the way a
	// user reading recent history would have it.
	model.viewport.GotoBottom()
	model.viewport.LineUp(1)
	scrolledTo := model.viewport.YOffset
	if model.viewport.AtBottom() {
		t.Fatal("expected to be scrolled up")
	}
	updated, _ = model.Update(mouseClickAt(2, row+1-(model.viewport.YOffset)))
	model = updated.(Model)
	if model.activeSub != "sub-1" {
		t.Fatal("pane should be open")
	}
	if model.viewport.YOffset != scrolledTo {
		t.Fatalf("opening pane must keep scroll position, got YOffset=%d want %d", model.viewport.YOffset, scrolledTo)
	}
	updated, _ = model.Update(mouseClickAt(2, row+1-(model.viewport.YOffset)))
	model = updated.(Model)
	if model.activeSub != "" {
		t.Fatal("pane should be closed")
	}
	if model.viewport.YOffset != scrolledTo {
		t.Fatalf("closing pane must keep scroll position, got YOffset=%d want %d", model.viewport.YOffset, scrolledTo)
	}
}

func TestPasteIsSanitizedIntoSingleLine(t *testing.T) {
	model := newTestModel(t)
	paste := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("line1\nline2\r\nline3\x07"), Paste: true}
	updated, _ := model.Update(paste)
	model = updated.(Model)
	if got := model.input.Value(); got != "line1 line2  line3" {
		t.Fatalf("paste not sanitized: %q", got)
	}
	// Cursor stays editable: Home moves to line start, typing inserts there.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyHome})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("X")})
	model = updated.(Model)
	if got := model.input.Value(); got != "Xline1 line2  line3" {
		t.Fatalf("cursor editing broken after paste: %q", got)
	}
}

// TestSubAgentToolCallHasPaneID verifies the agent tags sub_agent tool calls
// with the pane id generated by the delegate.
func TestSubAgentToolCallHasPaneID(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"x"`)))
	model = updated.(Model)
	updated, _ = model.Update(toolMsg{call: agent.ToolCall{Name: "sub_agent", SubAgentID: "sub-1"}})
	model = updated.(Model)
	pane := model.subPanes["sub-1"]
	if pane == nil {
		t.Fatal("pane missing")
	}
	if pane.running {
		t.Fatal("toolMsg should defensively stop the pane")
	}
}

// TestMouseSequenceRemnantNotTyped reproduces the wheel-report leak: a relay
// terminal splits "ESC[<64;156;19M" so the body reaches Update as runes.
func TestMouseSequenceRemnantNotTyped(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("[<64;156;19M")})
	model = updated.(Model)
	if got := model.input.Value(); got != "" {
		t.Fatalf("mouse remnant leaked into input: %q", got)
	}
	// Split variant: chunks arrive one by one.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("[<64;15")})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("6;19M")})
	model = updated.(Model)
	if got := model.input.Value(); got != "" {
		t.Fatalf("split mouse remnant leaked into input: %q", got)
	}
	// Normal typing is unaffected.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("[link] ok")})
	model = updated.(Model)
	if got := model.input.Value(); got != "[link] ok" {
		t.Fatalf("normal typing broken: %q", got)
	}
}

// TestMouseRemnantMergedWithTyping covers the coalesced case: the wheel body
// and the user's next keystrokes arrive in a single runes message.
func TestMouseRemnantMergedWithTyping(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("[<64;102;20Mhello")})
	model = updated.(Model)
	if got := model.input.Value(); got != "hello" {
		t.Fatalf("remnant not stripped, input=%q", got)
	}
	if model.mouseJunkActive {
		t.Fatal("junk state should be cleared after terminator")
	}
}

func TestMouseToggleCommand(t *testing.T) {
	model := newTestModel(t)
	if !model.mouseEnabled {
		t.Fatal("mouse should be on by default")
	}
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/mouse")})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(Model)
	if model.mouseEnabled {
		t.Fatal("/mouse should disable mouse capture")
	}
	if !strings.Contains(model.status, "mouse=off") {
		t.Fatalf("status should show mouse=off: %q", model.status)
	}
	// With capture off, mouse events are ignored.
	updated, _ = model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown, X: 5, Y: 5})
	model = updated.(Model)
	// Toggling back on re-enables.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/mouse")})
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(Model)
	if !model.mouseEnabled || strings.Contains(model.status, "mouse=off") {
		t.Fatalf("/mouse should re-enable: enabled=%v status=%q", model.mouseEnabled, model.status)
	}
}
