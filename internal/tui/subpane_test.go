package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tinycode/internal/agent"
	"tinycode/internal/session"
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

// TestFlushDoesNotPaintTurnTwice reproduces the duplicated-turn screenshot:
// flushStreamingLine used to append the history line (which repaints) BEFORE
// clearing the streaming buffers, so the painted frame held the same turn as
// history plus a live streaming block — and with the render tick stopped at
// turn end, that duplicated frame stayed on screen for good.
func TestFlushDoesNotPaintTurnTwice(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	model = updated.(Model)
	// A streamed answer with the typewriter still catching up (mid-reveal).
	model.currentResponse = "HELLO WORLD STREAM"
	model.thinkingContent = "THINKING"
	model.typewriterPos = 6         // "HELLO " revealed so far
	model.thinkingTypewriterPos = 4 // "THIN" revealed so far
	model.thinkingStart = time.Now()

	updated, _ = model.Update(doneMsg{})
	model = updated.(Model)

	if got := strings.Count(model.lastViewport, "HELLO"); got != 1 {
		t.Fatalf("flushed turn painted %d times in the final frame:\n%s", got, model.lastViewport)
	}
	// Thinking is folded by default; expand the process fold and thinking block
	// to verify the flushed history line paints it exactly once.
	model.expandedProcess[0] = true
	model.expandedThinking[0] = true
	model.updateViewport()
	if got := strings.Count(model.lastViewport, "THINKING"); got != 1 {
		t.Fatalf("flushed thinking painted %d times in the final frame:\n%s", got, model.lastViewport)
	}
	if model.currentResponse != "" || model.thinkingContent != "" {
		t.Fatal("streaming buffers should be cleared after flush")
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
	expandAllProcessFolds(&model)
	var clickRow int
	found := false
	for i, l := range strings.Split(model.renderLines(), "\n") {
		_ = i
		if strings.Contains(l, "子任务") {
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
	if !strings.Contains(view, "子任务: scan") {
		t.Fatal("sub-agent pane not rendered in view")
	}
	// Clicking again closes the pane.
	updated, _ = model.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 2, Y: clickRow + 1})
	model = updated.(Model)
	if model.activeSub != "" || strings.Contains(model.View(), "子任务: scan") {
		t.Fatal("pane should be closed after second click")
	}
}

// TestSubAgentOverlayFloatsWithCloseChip verifies the replay opens as a
// centered box floating over the conversation (not the old right dock): the
// header carries the ✕ close chip, clicking the chip dismisses it, and
// clicks inside the box leave it open.
func TestSubAgentOverlayFloatsWithCloseChip(t *testing.T) {
	model := newTestModel(t)
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"scan"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"done"`)))
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{Name: "sub_agent", Input: `{"task":"scan"}`, Output: "report", SubAgentID: "sub-1"}})
	model = updated.(Model)
	expandAllProcessFolds(&model)

	content := model.renderLines()
	row := -1
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "子任务") {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("sub_agent card not rendered:\n%s", content)
	}
	updated, _ = model.Update(mouseClickAt(2, row+1))
	model = updated.(Model)
	if model.activeSub != "sub-1" {
		t.Fatalf("overlay should be open, activeSub=%q", model.activeSub)
	}
	view := model.View()
	for _, want := range []string{"子任务: scan", "✕", "esc 关闭"} {
		if !strings.Contains(view, want) {
			t.Fatalf("overlay view missing %q:\n%s", want, view)
		}
	}
	// A click inside the box must not close it (and must not fall through to
	// the chat underneath).
	updated, _ = model.Update(mouseClickAt(model.subOverlayX()+5, subOverlayHeaderY+3))
	model = updated.(Model)
	if model.activeSub != "sub-1" {
		t.Fatalf("clicks inside the box must keep the overlay open, activeSub=%q", model.activeSub)
	}
	// The ✕ chip at the header's right edge closes it.
	updated, _ = model.Update(mouseClickAt(model.subOverlayX()+model.subOverlayWidth()-2, subOverlayHeaderY))
	model = updated.(Model)
	if model.activeSub != "" {
		t.Fatalf("close chip should dismiss the overlay, activeSub=%q", model.activeSub)
	}
	if strings.Contains(model.View(), "子任务: scan") {
		t.Fatal("overlay should be gone from the view after closing")
	}
}

// TestTaskOutputRendersAsSameAgent verifies the report-collection line wears
// the dispatching agent's identity (same box, same 类型·任务 summary) and
// opens the same replay modal instead of flattening into the conversation.
func TestTaskOutputRendersAsSameAgent(t *testing.T) {
	model := newTestModel(t)
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"扫描代码","agentType":"explorer","bg":true`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"text","text":"最终报告"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"done"`)))
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{
		Name: "sub_agent", Input: `{"task":"扫描代码","subagent_type":"explorer"}`,
		Output: "sub-agent sub-1 dispatched in background. …", SubAgentID: "sub-1", SubAgentAsync: true,
	}})
	model = updated.(Model)
	updated, _ = model.Update(toolMsg{call: agent.ToolCall{
		Name: "task_output", Input: `{"task_id":"sub-1"}`,
		Output: "task sub-1 completed:\n最终报告", Succeeded: true,
	}})
	model = updated.(Model)
	expandAllProcessFolds(&model)

	content := model.renderLines()
	if got := strings.Count(content, "explorer · 扫描代码"); got < 2 {
		t.Fatalf("dispatch and result cards should share the agent summary, got %d:\n%s", got, content)
	}
	row := -1
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "◈ 子任务") {
			row = i // last one = the result card
		}
	}
	if row < 0 {
		t.Fatal("result card not rendered")
	}
	// 点击结果行打开同一个回放模态框，不平铺。
	updated, _ = model.Update(mouseClickAt(2, row+1))
	model = updated.(Model)
	if model.activeSub != "sub-1" {
		t.Fatalf("clicking the result should open the replay modal, activeSub=%q", model.activeSub)
	}
	if model.expandedTools[len(model.manager.CurrentLines())-1] {
		t.Fatal("result line must not expand in place")
	}
	if view := model.View(); !strings.Contains(view, "子任务 · explorer: 扫描代码") {
		t.Fatalf("modal should show the agent title:\n%s", view)
	}
}

// TestHistoryReloadSeedsResultModal verifies a reloaded session (no live
// panes) still opens the agent's modal from both the dispatch and the
// report-collection card, rebuilt from the persisted lines.
func TestHistoryReloadSeedsResultModal(t *testing.T) {
	model := newTestModel(t)
	model.appendLine(session.Line{
		Type: "tool", ToolName: "sub_agent",
		ToolInput:  `{"task":"深挖问题","subagent_type":"explorer"}`,
		ToolOutput: "sub-agent sub-9 dispatched in background. …",
		SubAgentID: "sub-9",
	})
	model.appendLine(session.Line{
		Type: "tool", ToolName: "task_output",
		ToolInput:  `{"task_id":"sub-9"}`,
		ToolOutput: "task sub-9 completed:\n这是完整报告",
		Duration:   "1.2s",
	})
	expandAllProcessFolds(&model)
	content := model.renderLines()
	var rows []int
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "子任务") {
			rows = append(rows, i)
		}
	}
	if len(rows) != 2 {
		t.Fatalf("dispatch and result cards should both render as the agent, got %d:\n%s", len(rows), content)
	}
	// 点击收取行打开还原出的模态框。
	updated, _ := model.Update(mouseClickAt(2, rows[1]+1))
	model = updated.(Model)
	if model.activeSub != "sub-9" {
		t.Fatalf("result card should open the pane, activeSub=%q", model.activeSub)
	}
	pane := model.subPanes["sub-9"]
	if pane == nil || pane.task != "深挖问题" || pane.agentType != "explorer" {
		t.Fatalf("pane should be seeded from history: %+v", pane)
	}
	if len(pane.lines) != 2 || pane.lines[1].Content != "这是完整报告" {
		t.Fatalf("pane should hold task + bare report: %+v", pane.lines)
	}
	if view := model.View(); !strings.Contains(view, "这是完整报告") {
		t.Fatalf("modal should show the persisted report:\n%s", view)
	}
	// 关闭后点派发行，重开的是同一个 agent 面板。
	model.toggleSubPane("sub-9") // close
	if model.activeSub != "" {
		t.Fatal("pane should be closed first")
	}
	updated, _ = model.Update(mouseClickAt(2, rows[0]+1))
	model = updated.(Model)
	if model.activeSub != "sub-9" {
		t.Fatalf("dispatch card should reopen the same agent pane, activeSub=%q", model.activeSub)
	}
}

// TestLegacyLinesStillOpenModal covers sessions persisted before SubAgentID:
// the dispatch id is recovered from the output text, and a synchronous
// sub_agent line falls back to a synthetic history id — both open the modal
// instead of flattening into the conversation.
func TestLegacyLinesStillOpenModal(t *testing.T) {
	model := newTestModel(t)
	model.appendLine(session.Line{
		Type: "tool", ToolName: "sub_agent",
		ToolInput:  `{"task":"旧后台任务","subagent_type":"scout"}`,
		ToolOutput: "sub-agent sub-old-1 dispatched in background. …",
	})
	model.appendLine(session.Line{
		Type: "tool", ToolName: "task_output",
		ToolInput:  `{"task_id":"sub-old-1"}`,
		ToolOutput: "task sub-old-1 completed:\n旧报告",
	})
	model.appendLine(session.Line{
		Type: "tool", ToolName: "sub_agent",
		ToolInput:  `{"task":"旧同步任务"}`,
		ToolOutput: "旧同步报告内容",
	})
	expandAllProcessFolds(&model)
	content := model.renderLines()
	if got := strings.Count(content, "scout · 旧后台任务"); got < 2 {
		t.Fatalf("legacy dispatch and result cards should share the agent summary, got %d:\n%s", got, content)
	}
	// 同步行（无法提取 id）也能打开还原的结果模态框。
	var rows []int
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "旧同步任务") {
			rows = append(rows, i)
		}
	}
	if len(rows) == 0 {
		t.Fatalf("legacy sync card not rendered:\n%s", content)
	}
	updated, _ := model.Update(mouseClickAt(2, rows[len(rows)-1]+1))
	model = updated.(Model)
	if model.activeSub == "" {
		t.Fatal("legacy sync card should open a seeded modal")
	}
	pane := model.subPanes[model.activeSub]
	if pane == nil || pane.task != "旧同步任务" || len(pane.lines) != 2 || pane.lines[1].Content != "旧同步报告内容" {
		t.Fatalf("legacy sync pane should be seeded from its output: %+v", pane)
	}
}

// TestRunningSubAgentCardVisibleBeforeCompletion verifies the async dispatch
// UX: the moment the start event arrives — long before the sub_agent tool call
// returns — a live "运行中" card shows in the conversation and clicking it
// opens the streaming pane.
func TestRunningSubAgentCardVisibleBeforeCompletion(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"deep scan","bg":true`)))
	model = updated.(Model)

	content := model.renderLines()
	if !strings.Contains(content, "运行中") {
		t.Fatalf("running card should be visible immediately:\n%s", content)
	}
	if !strings.Contains(content, "deep scan") {
		t.Fatalf("running card should show the task:\n%s", content)
	}
	// The card is clickable even though no tool line exists yet.
	row := -1
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "运行中") {
			row = i
		}
	}
	if row < 0 {
		t.Fatal("running card row not found")
	}
	updated, _ = model.Update(mouseClickAt(2, row+1))
	model = updated.(Model)
	if model.activeSub != "sub-1" {
		t.Fatalf("clicking the running card should open the live pane, activeSub=%q", model.activeSub)
	}
	if !strings.Contains(model.View(), "子任务: deep scan") {
		t.Fatal("live pane should render after clicking the running card")
	}
}

// TestAsyncDispatchSurvivesToolMsgAndTurnEnd walks the full background flow:
// dispatch toolMsg keeps the pane running, the turn ends while the run is
// still streaming, and the late done event finalizes the pane and appends the
// collection hint.
func TestAsyncDispatchSurvivesToolMsgAndTurnEnd(t *testing.T) {
	model := newTestModel(t)
	model.busy = true
	updated, _ := model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"scan","bg":true`)))
	model = updated.(Model)

	updated, _ = model.Update(toolMsg{call: agent.ToolCall{
		Name: "sub_agent", Input: `{"task":"scan"}`, Output: "dispatched", SubAgentID: "sub-1", SubAgentAsync: true,
	}})
	model = updated.(Model)
	if pane := model.subPanes["sub-1"]; pane == nil || !pane.running {
		t.Fatal("async dispatch must not finalize the pane")
	}
	if content := model.renderLines(); !strings.Contains(content, "运行中") {
		t.Fatalf("dispatch line should render as running:\n%s", content)
	}
	// The dispatch line is linked for later replay clicks.
	if got := model.subAgentByLine[len(model.manager.CurrentLines())-1]; got != "sub-1" {
		t.Fatalf("dispatch line not linked to pane, got %q", got)
	}

	// Turn ends while the background run continues.
	updated, _ = model.Update(doneMsg{})
	model = updated.(Model)
	if model.busy {
		t.Fatal("turn should be finished")
	}
	if pane := model.subPanes["sub-1"]; pane == nil || !pane.running {
		t.Fatal("doneMsg must not kill a still-running background pane")
	}

	// The run finishes later: pane finalizes and a system note tells the user
	// how to collect the report.
	updated, _ = model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"done"`)))
	model = updated.(Model)
	if pane := model.subPanes["sub-1"]; pane.running {
		t.Fatal("pane should finalize on its done event")
	}
	lines := model.manager.CurrentLines()
	last := lines[len(lines)-1]
	if last.Type != "system" || !strings.Contains(last.Content, "后台子任务") || !strings.Contains(last.Content, "task_output") {
		t.Fatalf("expected background completion note, got %s: %q", last.Type, last.Content)
	}
}

// TestSyncRunStillFinalizesOnToolMsg guards the synchronous path: after the
// done event, the tool message still finalizes a pane that missed its event.
func TestSyncRunStillFinalizesOnToolMsg(t *testing.T) {
	model := newTestModel(t)
	updated, _ := model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"x"`)))
	model = updated.(Model)
	if pane := model.subPanes["sub-1"]; pane == nil || !pane.running {
		t.Fatal("pane should be running after start")
	}
	// Simulate a lost done event: the tool message is the safety net.
	updated, _ = model.Update(toolMsg{call: agent.ToolCall{Name: "sub_agent", SubAgentID: "sub-1"}})
	model = updated.(Model)
	if pane := model.subPanes["sub-1"]; pane.running {
		t.Fatal("sync toolMsg should defensively finalize the pane")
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
	// Keep the tool card visible: expand its turn's process fold and add a
	// trailing user line so scrolling up one line still leaves the card on screen.
	model.appendLine(session.Line{Type: "user", Content: "trailing line"})
	expandAllProcessFolds(&model)
	content := model.renderLines()
	row := -1
	for i, l := range strings.Split(content, "\n") {
		if strings.Contains(l, "子任务") {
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

func TestPasteTextBecomesAttachment(t *testing.T) {
	model := newTestModel(t)
	// Any bracketed paste becomes a pasted-text attachment, even single-line.
	paste := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("hello\x07world\n"), Paste: true}
	updated, _ := model.Update(paste)
	model = updated.(Model)
	if got := model.input.Value(); got != "[Pasted text #1 +1 lines]" {
		t.Fatalf("pasted text should become inline marker, got %q", got)
	}
	if len(model.attachments) != 1 || model.attachments[0].kind != "text" || model.attachments[0].lines != 1 {
		t.Fatalf("expected one 1-line text attachment, got %+v", model.attachments)
	}
	if model.attachments[0].text != "helloworld" {
		t.Fatalf("pasted text = %q", model.attachments[0].text)
	}
	if !strings.Contains(model.renderInputView(), "[Pasted text #1 +1 lines]") {
		t.Fatalf("input view should contain pasted marker: %q", model.renderInputView())
	}

	// Typing still works normally after the inline marker.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("X")})
	model = updated.(Model)
	if got := model.input.Value(); got != "[Pasted text #1 +1 lines]X" {
		t.Fatalf("typing after paste = %q", got)
	}

	// Multi-line paste becomes another 3-line attachment.
	model.input.SetValue("")
	model.attachments = nil
	model.attachSeq = 0
	paste = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("line1\nline2\r\nline3"), Paste: true}
	updated, _ = model.Update(paste)
	model = updated.(Model)
	if got := model.input.Value(); got != "[Pasted text #1 +3 lines]" {
		t.Fatalf("multi-line paste marker = %q", got)
	}
	if len(model.attachments) != 1 || model.attachments[0].kind != "text" || model.attachments[0].lines != 3 {
		t.Fatalf("expected one 3-line text attachment, got %+v", model.attachments)
	}
	if !strings.Contains(model.renderInputView(), "[Pasted text #1 +3 lines]") {
		t.Fatalf("input view should contain pasted marker: %q", model.renderInputView())
	}
	if !strings.Contains(model.attachments[0].text, "line1\nline2\nline3") {
		t.Fatalf("pasted text not preserved: %q", model.attachments[0].text)
	}

	// Backspace removes the inline marker and the attachment as one element.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	model = updated.(Model)
	if len(model.attachments) != 0 {
		t.Fatalf("backspace should remove attachment: %+v", model.attachments)
	}
	if got := model.input.Value(); got != "" {
		t.Fatalf("backspace should remove inline marker: %q", got)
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
	// /mouse takes no arguments, so one Enter runs it directly.
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = updated.(Model)
	if model.mouseEnabled || model.input.Value() != "" {
		t.Fatalf("/mouse should execute directly: enabled=%v input=%q", model.mouseEnabled, model.input.Value())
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

// TestSyncToolLineCarriesSubTrace verifies the synchronous path: by the time
// the tool line lands the pane has streamed its whole run, and the persisted
// line carries the full node trail for post-reload replay.
func TestSyncToolLineCarriesSubTrace(t *testing.T) {
	model := newTestModel(t)
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"查问题"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"thinking","text":"分析中"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"tool","toolName":"grep","toolInput":"{\"pattern\":\"bug\"}","toolOutput":"a.go:1"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"text","text":"结论"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"done"`)))
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{
		Name: "sub_agent", Input: `{"task":"查问题"}`, Output: "结论", SubAgentID: "sub-1",
	}})
	model = updated.(Model)

	lines := model.manager.CurrentLines()
	last := lines[len(lines)-1]
	if len(last.SubTrace) == 0 {
		t.Fatalf("sync sub_agent line should persist the pane trail, lines=%+v", last)
	}
	var kinds []string
	for _, l := range last.SubTrace {
		kinds = append(kinds, l.Type)
	}
	// tool 事件先折叠流式文本：user, assistant(思考+文本), tool, assistant(结论)
	if got := strings.Join(kinds, ","); got != "user,assistant,tool,assistant" {
		t.Fatalf("unexpected trail: %s", got)
	}
	if last.SubTrace[2].ToolName != "grep" || last.SubTrace[2].ToolOutput != "a.go:1" {
		t.Fatalf("trail tool node incomplete: %+v", last.SubTrace[2])
	}
}

// TestAsyncDonePersistsTraceToDispatchLine verifies the background path: the
// dispatch line is persisted first, and the late done event attaches the full
// trail onto it so a reload replays every step.
func TestAsyncDonePersistsTraceToDispatchLine(t *testing.T) {
	model := newTestModel(t)
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"start","task":"后台扫描","bg":true`)))
	updated, _ := model.Update(toolMsg{call: agent.ToolCall{
		Name: "sub_agent", Input: `{"task":"后台扫描"}`, Output: "dispatched", SubAgentID: "sub-1", SubAgentAsync: true,
	}})
	model = updated.(Model)
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"tool","toolName":"read_file","toolInput":"{\"path\":\"x.go\"}","toolOutput":"body"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"text","text":"扫描完成"`)))
	model.Update(outputMsg("\x00subagent:" + subEventJSON(`"kind":"done"`)))

	// The dispatch line is the first tool line; its trail must hold the whole run.
	var dispatch *session.Line
	for i := range model.manager.CurrentLines() {
		l := &model.manager.CurrentLines()[i]
		if l.ToolName == "sub_agent" {
			dispatch = l
			break
		}
	}
	if dispatch == nil || len(dispatch.SubTrace) == 0 {
		t.Fatalf("dispatch line should carry the trail after done: %+v", dispatch)
	}
	foundTool, foundText := false, false
	for _, l := range dispatch.SubTrace {
		if l.Type == "tool" && l.ToolName == "read_file" {
			foundTool = true
		}
		if l.Type == "assistant" && strings.Contains(l.Content, "扫描完成") {
			foundText = true
		}
	}
	if !foundTool || !foundText {
		t.Fatalf("trail missing nodes (tool=%v text=%v): %+v", foundTool, foundText, dispatch.SubTrace)
	}
}

// TestHistoryReloadSeedsFullTrace verifies the actual gap this feature closes:
// a reloaded session replays every node of the run (thinking, tool calls) —
// not just the task and the final report — from the persisted sub_trace.
func TestHistoryReloadSeedsFullTrace(t *testing.T) {
	model := newTestModel(t)
	model.appendLine(session.Line{
		Type: "tool", ToolName: "sub_agent",
		ToolInput:  `{"task":"深挖问题","subagent_type":"explorer"}`,
		ToolOutput: "sub-agent sub-7 dispatched in background. …",
		SubAgentID: "sub-7",
		SubTrace: []session.Line{
			{Type: "user", Content: "深挖问题"},
			{Type: "assistant", Content: "", Thinking: "先看目录结构"},
			{Type: "tool", ToolName: "grep", ToolInput: `{"pattern":"bug"}`, ToolOutput: "a.go:10"},
		},
	})
	model.appendLine(session.Line{
		Type: "tool", ToolName: "task_output",
		ToolInput:  `{"task_id":"sub-7"}`,
		ToolOutput: "task sub-7 completed:\n完整报告",
	})
	model.renderLines()
	model.toggleSubPane("sub-7")
	pane := model.subPanes["sub-7"]
	if pane == nil {
		t.Fatal("pane should open")
	}
	if len(pane.lines) != 3 {
		t.Fatalf("pane should replay the full trail, got %+v", pane.lines)
	}
	if pane.lines[1].Thinking != "先看目录结构" {
		t.Fatalf("thinking node not restored: %+v", pane.lines[1])
	}
	if pane.lines[2].ToolName != "grep" || pane.lines[2].ToolOutput != "a.go:10" {
		t.Fatalf("tool node not restored: %+v", pane.lines[2])
	}
	// 渲染层应把还原的节点真正画出来（展开过程折叠与思考块后可见思考内容 +
	// 工具卡；工具卡折叠态显示动词摘要与行数提示，展开才见输出）。
	pane.expandedProcess[0] = true
	pane.expandedThinking[1] = true
	content := renderConversation(pane.view(80))
	if !strings.Contains(content, "先看目录结构") || !strings.Contains(content, "搜索") {
		t.Fatalf("restored nodes not rendered:\n%s", content)
	}
}
