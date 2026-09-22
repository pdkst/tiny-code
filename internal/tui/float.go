package tui

import (
	"encoding/json"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"

	"tiny-code/internal/session"
)

// Floating panes: the file viewer opened from file tool cards docks to the
// right side of the terminal; the sub-agent replay floats as a large centered
// box OVER the conversation. Both hover above the chat — the main viewport
// always keeps the full width, so opening or closing one never reflows or
// rescrolls the conversation.

// maxFileViewLines caps the content rendered inside the file viewer so a
// pathological read can't stall the TUI.
const maxFileViewLines = 5000

// floatPaneWidth is the terminal width reserved for a floating pane.
func (m *Model) floatPaneWidth() int {
	return max(40, m.width*2/5)
}

// paneBodyHeight is the viewport height inside a floating pane: the body area
// (status bar and input box removed) minus the pane header and box borders,
// so the whole pane block matches the main body's row count.
func (m *Model) paneBodyHeight() int {
	vpH := max(5, m.height-statusBarHeight-inputBoxHeight)
	return max(4, vpH-3)
}

// floatOpen reports whether any floating pane is currently shown.
func (m *Model) floatOpen() bool { return m.fileView != nil || m.activeSub != "" }

// layoutPanes sizes the open floating panes for the current terminal size.
func (m *Model) layoutPanes() {
	if pane := m.activePane(); pane != nil {
		w, h := m.subOverlayVpSize()
		pane.vp = viewport.New(w, h)
		pane.repaint(w, true)
	}
	if m.fileView != nil {
		w, h := m.paneVpSize()
		m.fileView.layout(w, h)
	}
}

func (m *Model) paneVpSize() (int, int) {
	return max(20, m.floatPaneWidth()-4), m.paneBodyHeight()
}

// --- sub-agent overlay: a centered box floating over the conversation ---

// subOverlayVMargin is how many body rows of chat stay visible above and
// below the sub-agent overlay box, so it reads as hovering over the
// conversation rather than replacing it.
const subOverlayVMargin = 1

// subOverlayCloseZone is the header's right-edge column range that acts as
// the ✕ close button.
const subOverlayCloseZone = 12

// subOverlayHeaderY is the screen row of the overlay's header bar (below the
// status bar and the top chat margin).
const subOverlayHeaderY = 1 + subOverlayVMargin

// subOverlayWidth is the overlay's width: about four fifths of the terminal
// so the conversation peeks out on both sides; narrow terminals use what
// there is.
func (m *Model) subOverlayWidth() int {
	w := m.width * 4 / 5
	if w < 60 {
		w = min(m.width, 60)
	}
	return max(20, w)
}

func (m *Model) subOverlayX() int { return max(0, (m.width-m.subOverlayWidth())/2) }

// subOverlayVpSize sizes the replay viewport inside the overlay box (minus
// box borders/padding and the header bar).
func (m *Model) subOverlayVpSize() (int, int) {
	return max(20, m.subOverlayWidth()-4), max(4, m.paneBodyHeight()-2*subOverlayVMargin)
}

// pointInSubOverlay reports whether a screen position lands on the floating
// sub-agent overlay (header bar or box), which routes mouse events to the
// pane instead of the chat underneath.
func (m Model) pointInSubOverlay(x, y int) bool {
	pane := m.activePane()
	if pane == nil || pane.vp.Height <= 0 {
		return false
	}
	left := m.subOverlayX()
	right := left + m.subOverlayWidth()
	bottom := subOverlayHeaderY + 2 + pane.vp.Height // header + box borders + viewport
	return x >= left && x < right && y >= subOverlayHeaderY && y <= bottom
}

// ensureSubPaneLayout sizes a sub-agent pane's viewport right before it is
// shown (a pane that streamed while never being opened has no viewport yet).
func (m *Model) ensureSubPaneLayout(pane *subAgentPane) {
	w, h := m.subOverlayVpSize()
	if pane.vp.Width == w && pane.vp.Height == h {
		return
	}
	pane.vp = viewport.New(w, h)
	pane.repaint(w, true)
}

// openFileView opens the floating file viewer for a persisted file tool line
// (read_file shows the returned content, write/edit show the diff). Clicking
// the same file again closes the viewer; opening a different one switches.
func (m *Model) openFileView(lineIdx int) {
	lines := m.manager.CurrentLines()
	if lineIdx < 0 || lineIdx >= len(lines) {
		return
	}
	line := lines[lineIdx]
	if m.fileView != nil && m.fileView.path == filePathFromInput(line.ToolInput) {
		m.fileView = nil
		return
	}
	fv := newFileViewPane(line)
	w, h := m.paneVpSize()
	fv.layout(w, h)
	m.fileView = fv
	m.activeSub = "" // floating panes are mutually exclusive
}

// closeFloatPanes dismisses whichever floating pane is open.
func (m *Model) closeFloatPanes() {
	m.fileView = nil
	m.activeSub = ""
}

// renderFileViewPane renders the open file viewer as a self-contained block
// of exact floatPaneWidth-wide rows, ready for overlayRight.
func (m Model) renderFileViewPane() (string, int) {
	if m.fileView == nil {
		return "", 0
	}
	return m.floatPaneBlock("▤ "+m.fileView.path, "esc 关闭", m.fileView.vp)
}

// renderSubOverlay renders the open sub-agent replay as a centered floating
// block: a state-colored header bar (title left, run state and ✕ close chip
// right) over a rounded box holding the replay viewport. Esc and a second
// click on the card close it too.
func (m Model) renderSubOverlay() string {
	pane := m.activePane()
	if pane == nil {
		return ""
	}
	w := m.subOverlayWidth()
	state, stateColor := "已完成", lipgloss.Color("250")
	border := cAccent
	switch {
	case pane.running:
		state, stateColor, border = "运行中", cWarn, cWarn
	case pane.failed:
		state, stateColor, border = "失败", cErr, cardBorderFail
	}
	title := "◈ 子任务"
	if pane.agentType != "" {
		title += " · " + pane.agentType
	}
	title += ": " + pane.task
	right := lipgloss.NewStyle().Foreground(stateColor).Render(state) + "  " +
		lipgloss.NewStyle().Foreground(cInk).Background(cErr).Bold(true).Render("✕") + " " +
		lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Render("esc 关闭") + " "
	inner := max(8, w-2) // header padding
	title = truncateToWidth(title, max(8, inner-lipgloss.Width(right)))
	if gap := inner - lipgloss.Width(title) - lipgloss.Width(right); gap > 0 {
		title += strings.Repeat(" ", gap) // push the close chip to the right edge
	}
	header := lipgloss.NewStyle().
		Foreground(lipgloss.Color("15")).
		Background(lipgloss.Color("62")).
		Padding(0, 1).
		Width(w).
		Render(title + right)
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(border).
		PaddingLeft(1).PaddingRight(1).
		Width(w - 4).
		Render(pane.vp.View())
	return header + "\n" + box
}

// floatPaneBlock assembles a colored header bar and a bordered viewport into
// the pane block. The block's row count matches the main body (header + box
// borders + viewport height), so overlay rows line up without seams.
func (m Model) floatPaneBlock(title, hint string, vp viewport.Model) (string, int) {
	w := m.floatPaneWidth()
	hint = " · " + hint + " "
	title = truncateToWidth(title, max(8, w-lipgloss.Width(hint)-4))
	header := lipgloss.NewStyle().
		Foreground(lipgloss.Color("15")).
		Background(lipgloss.Color("62")).
		Padding(0, 1).
		Width(w).
		Render(title + hint)
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("62")).
		PaddingLeft(1).PaddingRight(1).
		Width(w - 4).
		Render(vp.View())
	return header + "\n" + box, w
}

// overlayRight composites pane over the right paneW columns of body: each
// body row is cut to the left region (ANSI-aware) and the pane's row replaces
// the covered part, so the pane hovers above the content instead of
// reflowing it. Body rows below the pane's height stay untouched.
func overlayRight(body, pane string, totalW, paneW int) string {
	leftW := max(0, totalW-paneW)
	if leftW == 0 {
		return pane
	}
	cut := lipgloss.NewStyle().MaxWidth(leftW)
	bodyRows := strings.Split(body, "\n")
	paneRows := strings.Split(pane, "\n")
	out := make([]string, len(bodyRows))
	for i, row := range bodyRows {
		if i >= len(paneRows) {
			out[i] = row
			continue
		}
		left := cut.Render(row)
		if pad := leftW - lipgloss.Width(left); pad > 0 {
			left += strings.Repeat(" ", pad)
		}
		out[i] = left + paneRows[i]
	}
	return strings.Join(out, "\n")
}

// overlayCentered composites pane over body at column paneX starting at row
// rowOffset: each covered body row is cut to the left margin (ANSI-aware) and
// the pane's row appended, so the box hovers above the conversation; body
// rows above and below the pane stay untouched and keep the chat visible.
func overlayCentered(body, pane string, totalW, paneW, paneX, rowOffset int) string {
	paneX = max(0, paneX)
	if paneX+paneW > totalW {
		paneX = max(0, totalW-paneW)
	}
	cut := lipgloss.NewStyle().MaxWidth(paneX)
	bodyRows := strings.Split(body, "\n")
	paneRows := strings.Split(pane, "\n")
	out := make([]string, len(bodyRows))
	for i, row := range bodyRows {
		j := i - rowOffset
		if j < 0 || j >= len(paneRows) {
			out[i] = row
			continue
		}
		left := cut.Render(row)
		if pad := paneX - lipgloss.Width(left); pad > 0 {
			left += strings.Repeat(" ", pad)
		}
		out[i] = left + paneRows[j]
	}
	return strings.Join(out, "\n")
}

// fileViewPane shows one file tool result (content or diff) in a floating pane.
type fileViewPane struct {
	path   string
	isDiff bool
	body   string

	vp          viewport.Model
	lastContent string
}

func newFileViewPane(line session.Line) *fileViewPane {
	return &fileViewPane{
		path:   filePathFromInput(line.ToolInput),
		isDiff: line.ToolName != "read_file",
		body:   line.ToolOutput,
	}
}

// layout sizes the viewer viewport; call on open and on terminal resize.
func (p *fileViewPane) layout(w, h int) {
	if p.vp.Width == w && p.vp.Height == h {
		return
	}
	p.vp = viewport.New(w, h)
	p.lastContent = ""
	p.repaint(w)
}

// repaint renders the pane body (diff-colored for writes/edits) into the
// viewport, starting at the top like a file preview should.
func (p *fileViewPane) repaint(w int) {
	if p.vp.Height <= 0 {
		return
	}
	inner := max(10, w-4)
	base := lipgloss.NewStyle().Foreground(lipgloss.Color("7"))
	body := truncateOutput(strings.TrimRight(p.body, "\n"), maxFileViewLines)
	rows := make([]string, 0, strings.Count(body, "\n")+1)
	for _, l := range strings.Split(body, "\n") {
		t := truncateToWidth(l, inner)
		if p.isDiff {
			t = renderDiffLine(t, base)
		} else {
			t = base.Render(t)
		}
		rows = append(rows, t)
	}
	content := strings.Join(rows, "\n")
	if content == p.lastContent {
		return
	}
	p.lastContent = content
	p.vp.SetContent(content)
	p.vp.SetYOffset(0)
}

// filePathFromInput extracts the target path from a file tool's raw input:
// JSON for model calls, "path|payload" (or space-separated) for manual ones.
func filePathFromInput(input string) string {
	var raw map[string]interface{}
	if err := json.Unmarshal([]byte(input), &raw); err == nil {
		p, _ := raw["path"].(string)
		return p
	}
	s := strings.TrimSpace(input)
	if i := strings.IndexAny(s, "| \t"); i >= 0 {
		return s[:i]
	}
	return s
}
