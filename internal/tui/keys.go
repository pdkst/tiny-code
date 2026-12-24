package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tinycode/internal/safety"
	"tinycode/internal/session"
	"tinycode/internal/slash"
)

// --- normal key handling (no overlay active) ---

func (m Model) handleNormalKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyCtrlV:
		return m, clipboardPasteCmd()
	case tea.KeyCtrlC:
		return m, tea.Quit
	case tea.KeyCtrlL:
		// Force a full repaint, keeping input and history (Claude Code Ctrl+L).
		m.applyLayout()
		return m, tea.ClearScreen
	case tea.KeyShiftTab:
		if !m.busy && m.input.Value() == "" {
			m.updateMode(string(safety.NextMode(m.state.Mode)))
			return m, nil
		}
	case tea.KeyEsc:
		if m.cancel != nil {
			m.cancel()
			m.cancel = nil
			m.busy = false
			m.interrupted = true
			// Persist whatever already streamed in so the partial answer
			// survives (and the frozen streaming block doesn't linger).
			m.flushStreamingLine()
			m.state.Interrupted = true
			m.appendLine(session.Line{Type: "system", Content: "[interrupt] cancelled"})
			m.refreshStatus("interrupted")
			m.announceQueued()
			return m, nil
		}
		if m.slashOpen {
			m.closeSlashCompletion()
			return m, nil
		}
		if m.floatOpen() {
			m.closeFloatPanes()
			return m, nil
		}
		// Double-Esc clears the input (first Esc does nothing here).
		now := time.Now()
		if now.Sub(m.lastEscAt) < 500*time.Millisecond && (strings.TrimSpace(m.input.Value()) != "" || len(m.attachments) > 0) {
			m.input.SetValue("")
			m.attachments = nil
			m.historyIdx = len(m.history)
		}
		m.lastEscAt = now
		return m, nil
	case tea.KeyUp:
		if m.handleHistoryUp() {
			return m, nil
		}
		m.viewport.LineUp(1)
		return m, nil
	case tea.KeyDown:
		if m.handleHistoryDown() {
			return m, nil
		}
		m.viewport.LineDown(1)
		return m, nil
	case tea.KeyPgUp:
		m.viewport.HalfPageUp()
		return m, nil
	case tea.KeyPgDown:
		m.viewport.HalfPageDown()
		return m, nil
	case tea.KeyEnter:
		return m.handleEnterKey()
	case tea.KeyCtrlT:
		if m.overlay == overlayTodo {
			m.closeOverlay()
			return m, nil
		}
		m.overlay = overlayTodo
		return m, nil
	}
	// Editing keys end a history-browsing session.
	switch msg.Type {
	case tea.KeyRunes, tea.KeySpace, tea.KeyBackspace, tea.KeyDelete, tea.KeyCtrlW, tea.KeyCtrlU, tea.KeyCtrlK:
		m.historyIdx = len(m.history)
	}
	// Pass unhandled keys to input for typing. The input keeps full readline
	// editing (←/→ word jumps via ctrl+b/f style bindings, ctrl+a/e home/end,
	// ctrl+k/u/w cut, ctrl+v paste, terminal-native copy via mouse selection).
	// Only ↑/↓ and PgUp/PgDn are reserved above for history scrolling.
	if msg.Type == tea.KeyRunes && msg.Paste {
		// Some terminals forward an empty bracketed paste for clipboard images
		// (Cmd+V / paste menu); fall back to reading the clipboard directly.
		if len(msg.Runes) == 0 {
			return m, clipboardPasteCmd()
		}
		// Bracketed paste becomes a pasted-text attachment chip.
		return m, m.insertPastedText(string(msg.Runes))
	}
	// Strip SGR mouse-sequence remnants. When a mouse report (e.g. wheel
	// "ESC[<64;156;19M") is split across reads — common over remote/relay
	// terminals — the ESC parses as Esc and the body types into the input as
	// garbage like "[<64;156;19M". The body can also arrive merged with the
	// user's next keystrokes in one message ("[<64;102;20Mhello"), so the
	// remnant is stripped as a prefix and only the remainder is typed.
	if msg.Type == tea.KeyRunes {
		// A read split landing right after "ESC[" is worse: bubbletea never
		// waits for an incomplete CSI on a short read, so it emits Alt+[ and
		// delivers the body ("<65;73;13M...") as plain runes afterwards.
		// Swallow that marker and treat the follow-ups as continuation junk.
		if m.mouseEnabled && msg.Alt && len(msg.Runes) == 1 && msg.Runes[0] == '[' {
			m.mouseJunkActive = true
			m.mouseJunkAt = time.Now()
			return m, nil
		}
		// The continuation state expires quickly: it only bridges chunks of
		// one split sequence, which arrive within milliseconds, and a stale
		// state must not eat user typing that merely looks like a fragment.
		mid := m.mouseJunkActive && time.Since(m.mouseJunkAt) < mouseJunkWindow
		s := string(msg.Runes)
		if rest, matched, terminated := stripMouseRemnant(s, mid); matched {
			m.mouseJunkActive = !terminated
			m.mouseJunkAt = time.Now()
			if rest == "" {
				return m, nil
			}
			msg.Runes = []rune(rest)
		} else {
			m.mouseJunkActive = false // not a continuation after all
		}
	}
	// Inline tokens (attachments and known skill mentions) behave as single
	// elements: arrow keys jump across them and Backspace/Delete removes the
	// whole token.
	switch msg.Type {
	case tea.KeyLeft:
		if m.moveCursorAcrossToken(-1) {
			return m, nil
		}
	case tea.KeyRight:
		if m.moveCursorAcrossToken(1) {
			return m, nil
		}
	case tea.KeyBackspace:
		if m.deleteTokenBeforeCursor() {
			return m, nil
		}
	case tea.KeyDelete:
		if m.deleteTokenAfterCursor() {
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.syncAttachments()
	m.refreshCompletion()
	return m, cmd
}

// mouseJunkWindow bounds how long mouseJunkActive may bridge chunks of one
// split mouse sequence. Continuations arrive within milliseconds; past that,
// the stream was cut for good and state must expire.
const mouseJunkWindow = 500 * time.Millisecond

// stripMouseRemnant removes leading SGR mouse-report bodies from s. A body is
// what's left of "ESC[<b;x;yM" when the ESC is parsed as a separate Esc key:
// a "[<b;x;y" prefix (midSequence=false) or a bare continuation "b;x;y"
// (midSequence=true, from a previous incomplete chunk). Wheel events batch
// readily over relay terminals, so one read can carry several reports glued
// together ("[<b;x;yM[<b;x;yM...") — keep consuming while another report (or
// an unterminated tail) follows. It returns the remaining text, whether s
// started with a report, and whether the last report was terminated by M/m
// (false means an incomplete tail was swallowed and more chunks may follow).
func stripMouseRemnant(s string, midSequence bool) (rest string, matched bool, terminated bool) {
	if rest, matched, terminated = stripOneMouse(s, midSequence); !matched {
		return s, false, false
	}
	for terminated {
		var more, last bool
		if rest, more, last = stripOneMouse(rest, false); !more {
			break
		}
		terminated = last
	}
	return rest, matched, terminated
}

// headlessMouseRemnant reports whether body starts with the strict SGR mouse
// payload "b;x;y" followed by its M/m terminator. Headless remnants are only
// trusted with this exact shape: "<memory" and "<12;34" must keep typing.
func headlessMouseRemnant(body string) bool {
	fields, i := 0, 0
	for {
		start := i
		for i < len(body) && body[i] >= '0' && body[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
		fields++
		if i >= len(body) {
			return false
		}
		if body[i] == ';' {
			i++
			continue
		}
		return fields == 3 && (body[i] == 'M' || body[i] == 'm')
	}
}

// stripOneMouse consumes at most one mouse-report body from the front of s,
// returning what follows it.
func stripOneMouse(s string, midSequence bool) (rest string, matched bool, terminated bool) {
	body := s
	if !midSequence {
		switch {
		case strings.HasPrefix(s, "[<"):
			body = s[2:]
		case strings.HasPrefix(s, "<"):
			// A bare "<b;x;y" remnant: the "[<" marker itself got split off
			// (observed from bubbletea traces). It can also be user text like
			// "<memory" or "<12;34", so only the strict SGR shape — three
			// numeric fields terminated by M/m within this message — is
			// treated as a remnant.
			body = s[1:]
			if !headlessMouseRemnant(body) {
				return s, false, false
			}
		default:
			return s, false, false
		}
		if body == "" {
			return s, false, false
		}
	} else {
		// A continuation chunk may re-carry the sequence head when the read
		// split right after "ESC[" or "ESC[<"; skip it before scanning.
		switch {
		case strings.HasPrefix(body, "[<"):
			body = body[2:]
		case strings.HasPrefix(body, "<"):
			body = body[1:]
		}
		if body == "" {
			// Head-only chunk: swallow and keep waiting for the body.
			return "", true, false
		}
	}
	for i, r := range body {
		if r == 'M' || r == 'm' {
			return body[i+1:], true, true
		}
		if r != ';' && (r < '0' || r > '9') {
			return s, false, false
		}
	}
	// Ran to the end without a terminator: incomplete remnant, swallow and
	// wait for the next chunk.
	return "", true, false
}

// toggleMouse flips mouse capture: on = click/wheel interaction, off = the
// terminal's native text selection and copy work again.
func (m *Model) toggleMouse() tea.Cmd {
	m.mouseEnabled = !m.mouseEnabled
	m.refreshStatus("")
	if m.mouseEnabled {
		m.appendLine(session.Line{Type: "system", Content: "mouse capture on — click & wheel active (/mouse to toggle)"})
		return func() tea.Msg { return tea.EnableMouseCellMotion() }
	}
	m.appendLine(session.Line{Type: "system", Content: "mouse capture off — native select/copy restored; scroll with ↑/↓ PgUp/PgDn (/mouse to toggle)"})
	return func() tea.Msg { return tea.DisableMouse() }
}

// announceQueued surfaces queued submissions that a failed/interrupted turn
// left pending, so they can't be silently forgotten.
func (m *Model) announceQueued() {
	if len(m.queue) > 0 {
		m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("队列中还有 %d 条输入，将在下一回合结束时自动发送", len(m.queue))})
	}
}

// rememberInput records a submitted prompt in the recall history (newest
// last), deduplicating consecutive repeats and capping the length.
func (m *Model) rememberInput(v string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return
	}
	if len(m.history) > 0 && m.history[len(m.history)-1] == v {
		return
	}
	m.history = append(m.history, v)
	if len(m.history) > 100 {
		m.history = m.history[len(m.history)-100:]
	}
	m.historyIdx = len(m.history)
}

// rememberQueueInput records queued submissions so ↑ finds them too.
func (m *Model) rememberQueueInput(v string) {
	m.rememberInput(v)
}

// handleHistoryUp recalls the previous history entry. Returns false when the
// key should keep scrolling the viewport (input non-empty and not browsing).
func (m *Model) handleHistoryUp() bool {
	browsing := m.historyIdx < len(m.history)
	if !browsing && strings.TrimSpace(m.input.Value()) != "" {
		return false
	}
	if len(m.history) == 0 {
		return true // nothing to recall; swallow the key so typing flows on
	}
	if !browsing {
		m.historyDraft = m.input.Value()
		m.historyIdx = len(m.history)
	}
	if m.historyIdx > 0 {
		m.historyIdx--
		m.input.SetValue(m.history[m.historyIdx])
		m.input.CursorEnd()
		m.syncAttachments()
	}
	return true
}

// handleHistoryDown walks forward through history, restoring the draft at the
// end. Returns false when not browsing so the key scrolls the viewport.
func (m *Model) handleHistoryDown() bool {
	if m.historyIdx >= len(m.history) {
		return false
	}
	m.historyIdx++
	if m.historyIdx == len(m.history) {
		m.input.SetValue(m.historyDraft)
	} else {
		m.input.SetValue(m.history[m.historyIdx])
	}
	m.input.CursorEnd()
	m.syncAttachments()
	return true
}

// --- Enter key handling ---

func (m Model) handleEnterKey() (tea.Model, tea.Cmd) {
	// Enter with the completion popup open commits the highlighted suggestion.
	// Slash commands that take no arguments execute right away (like a normal
	// Enter on the command); commands that accept arguments, file mentions and
	// skills only fill the input box and wait for further typing.
	if m.slashOpen && len(m.slashSuggestions) > 0 {
		executeNow := false
		if m.completionKind == "slash" && m.slashIndex < len(m.slashSuggestions) && len(m.attachments) == 0 {
			suggestion := m.slashSuggestions[m.slashIndex]
			if strings.HasPrefix(suggestion.Value, "/") && !slash.TakesArgs(suggestion.Value) {
				m.input.SetValue(suggestion.Value)
				m.input.CursorEnd()
				executeNow = true
			}
		}
		if !executeNow {
			m.applyCurrentSuggestion()
		}
		m.closeSlashCompletion()
		if !executeNow {
			return m, nil
		}
	}
	m.syncAttachments()
	value := m.plainInputValue()
	emptyInput := value == "" && len(m.attachments) == 0
	// Streaming thinking stays toggleable while the agent runs (this is when
	// users most often want to hide the live thinking text or peek at it).
	if m.pending == nil && emptyInput && m.busy && m.thinkingContent != "" {
		m.expandedThinking[-1] = !m.expandedThinking[-1]
		m.updateViewportStreaming()
		return m, nil
	}
	// Tool/thinking expansion when input is empty
	if !m.busy && m.pending == nil && emptyInput {
		lines := m.manager.CurrentLines()
		if len(lines) > 0 && m.viewport.AtBottom() {
			// Newest turn's overall process fold opens first when collapsed.
			if gid, defExpanded, ok := lastProcessTurn(lines); ok {
				expanded := defExpanded
				if val, set := m.expandedProcess[gid]; set {
					expanded = val
				}
				if !expanded {
					m.expandedProcess[gid] = true
					m.updateViewportStreaming()
					return m, nil
				}
			}
			// Try thinking expansion next (more specific)
			for i := len(lines) - 1; i >= 0; i-- {
				if lines[i].Type == "assistant" && lines[i].Thinking != "" {
					m.expandedThinking[i] = !m.expandedThinking[i]
					m.updateViewportStreaming()
					return m, nil
				}
			}
			// Then try tool expansion (file tools open the floating viewer,
			// sub_agent/task_output lines open the agent's replay modal)
			for i := len(lines) - 1; i >= 0; i-- {
				if lines[i].Type == "tool" {
					if id := m.subAgentByLine[i]; id != "" {
						m.toggleSubPane(id)
						m.updateViewportStreaming()
						return m, nil
					}
					if isFileTool(lines[i].ToolName) && !lines[i].Failed {
						m.openFileView(i)
					} else {
						m.expandedTools[i] = !m.expandedTools[i]
					}
					m.updateViewportStreaming()
					return m, nil
				}
			}
		}
	}

	if m.busy {
		// Queue submissions while the agent works (Claude Code semantics):
		// they are sent one per finished turn instead of being dropped.
		if len(m.attachments) > 0 {
			m.appendLine(session.Line{Type: "system", Content: "当前回合运行中，附件暂不支持排队，请等待回合结束"})
		} else if value != "" {
			m.queue = append(m.queue, value)
			m.rememberInput(value)
			m.appendLine(session.Line{Type: "system", Content: "已排队，当前回合结束后发送：" + value})
			m.closeSlashCompletion()
			m.input.SetValue("")
		}
		return m, nil
	}

	if value == "" && len(m.attachments) == 0 {
		return m, nil
	}

	// Handle slash commands (only when no attachments ride along)
	if len(m.attachments) == 0 && strings.HasPrefix(value, "/") {
		result := slash.Handle(value, m.state.Mode)
		if result.Handled {
			return m.handleSlashResult(value, result)
		}
	}

	// Regular input - run through agent
	return m.startAgent(value, m.attachments...)
}

// --- mouse handling ---

// handleMouse routes mouse input: wheel scrolls the pane under the cursor
// (main chat, the centered sub-agent overlay or the right-docked file
// viewer), and clicks toggle collapsible blocks — thinking, tool output, a
// sub_agent line which opens/closes its floating replay box over the
// conversation, or a file tool card which opens/closes the floating file
// viewer.
func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if !m.mouseEnabled {
		return m, nil
	}
	// Wheel events come through as press + wheel buttons.
	if msg.Action == tea.MouseActionPress {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.scrollAt(msg.X, msg.Y, -3)
			return m, nil
		case tea.MouseButtonWheelDown:
			m.scrollAt(msg.X, msg.Y, 3)
			return m, nil
		}
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	if m.overlay != overlayNone {
		return m, nil
	}
	// Clicks in the right-docked file viewer zone belong to the viewer. It
	// has no inner toggles (its rows are plain content), so they are simply
	// swallowed.
	if m.fileView != nil && msg.X >= m.width-m.floatPaneWidth() {
		return m, nil
	}
	// Clicks on the floating sub-agent overlay go to the pane: the ✕ chip at
	// the header's right edge closes it, inner rows toggle their targets, and
	// clicks on the chat margins around the box keep working on the visible
	// conversation underneath.
	if pane := m.activePane(); pane != nil && m.pointInSubOverlay(msg.X, msg.Y) {
		if msg.Y == subOverlayHeaderY {
			if msg.X >= m.subOverlayX()+m.subOverlayWidth()-subOverlayCloseZone {
				m.activeSub = ""
			}
			return m, nil
		}
		vr := msg.Y - subOverlayHeaderY - 2 // header bar + top box border
		if vr < 0 || vr >= pane.vp.Height {
			return m, nil
		}
		target, ok := pane.targets[vr+pane.vp.YOffset]
		if !ok {
			return m, nil
		}
		switch target.kind {
		case "process":
			pane.expandedProcess[target.lineIndex] = !target.expanded
		case "thinking":
			pane.expandedThinking[target.lineIndex] = !pane.expandedThinking[target.lineIndex]
		case "tool":
			pane.expandedTools[target.lineIndex] = !pane.expandedTools[target.lineIndex]
		case "pending":
			pane.expandedTools[target.lineIndex] = !pane.expandedTools[target.lineIndex]
		}
		pane.repaint(max(20, pane.vp.Width), false)
		return m, nil
	}
	cl, ok := m.contentLineAt(msg.X, msg.Y)
	if !ok {
		return m, nil
	}
	target, ok := m.toggleTargets[cl]
	if !ok {
		return m, nil
	}
	switch target.kind {
	case "process":
		m.expandedProcess[target.lineIndex] = !target.expanded
	case "thinking":
		m.expandedThinking[target.lineIndex] = !m.expandedThinking[target.lineIndex]
	case "tool":
		m.expandedTools[target.lineIndex] = !m.expandedTools[target.lineIndex]
	case "pending":
		m.expandedTools[target.lineIndex] = !m.expandedTools[target.lineIndex]
	case "subagent":
		id := target.paneID
		if id == "" {
			id = m.subAgentByLine[target.lineIndex]
		}
		if id != "" {
			m.toggleSubPane(id)
			return m, nil
		}
	case "fileview":
		// Whole file card: open the diff/content in the right floating viewer
		// (clicking the same card again closes it).
		m.openFileView(target.lineIndex)
		return m, nil
	}
	m.updateViewportStreaming()
	return m, nil
}

// scrollAt scrolls the main viewport, the centered sub-agent overlay or the
// right-docked file viewer depending on where the wheel event landed.
func (m *Model) scrollAt(x, y, lines int) {
	if m.fileView != nil && x >= m.width-m.floatPaneWidth() {
		if lines < 0 {
			m.fileView.vp.LineUp(-lines)
		} else {
			m.fileView.vp.LineDown(lines)
		}
		return
	}
	if pane := m.activePane(); pane != nil && m.pointInSubOverlay(x, y) {
		if lines < 0 {
			pane.vp.LineUp(-lines)
		} else {
			pane.vp.LineDown(lines)
		}
		return
	}
	if lines < 0 {
		m.viewport.LineUp(-lines)
	} else {
		m.viewport.LineDown(lines)
	}
}

// contentLineAt maps a terminal click position (0-based X/Y as delivered by
// tea.MouseMsg) to the viewport content line index. The screen layout is:
//
//	row 0            -> status bar
//	rows 1..Height   -> viewport body (left border at col 0, content at col 1)
//
// It returns false when the click falls outside the viewport body.
func (m Model) contentLineAt(x, y int) (int, bool) {
	vr := y - 1
	if vr < 0 || vr >= m.viewport.Height {
		return 0, false
	}
	if x < 1 {
		return 0, false
	}
	return vr + m.viewport.YOffset, true
}
