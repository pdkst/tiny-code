package tui

import (
	"encoding/json"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"

	"tiny-code/internal/session"
)

// Floating panes: the right side of the terminal can host a hover window —
// a file viewer opened by clicking a file tool card, or the sub-agent replay.
// Panes float OVER the conversation: the main viewport always keeps the full
// width, so opening or closing one never reflows or rescrolls the chat.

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
	w, h := m.paneVpSize()
	if pane := m.activePane(); pane != nil {
		pane.vp = viewport.New(w, h)
		pane.repaint(w, true)
	}
	if m.fileView != nil {
		m.fileView.layout(w, h)
	}
}

func (m *Model) paneVpSize() (int, int) {
	return max(20, m.floatPaneWidth()-4), m.paneBodyHeight()
}

// ensureSubPaneLayout sizes a sub-agent pane's viewport right before it is
// shown (a pane that streamed while never being opened has no viewport yet).
func (m *Model) ensureSubPaneLayout(pane *subAgentPane) {
	w, h := m.paneVpSize()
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

// renderFloatPane renders whichever floating pane is open as a self-contained
// block of exact floatPaneWidth-wide rows, ready for overlayRight.
func (m Model) renderFloatPane() (string, int) {
	if m.fileView != nil {
		return m.floatPaneBlock("▤ "+m.fileView.path, "esc 关闭", m.fileView.vp)
	}
	if pane := m.activePane(); pane != nil {
		state := "运行中"
		if !pane.running {
			state = "已完成"
		}
		title := "◈ 子任务"
		if pane.agentType != "" {
			title += " · " + pane.agentType
		}
		return m.floatPaneBlock(title+": "+pane.task, state, pane.vp)
	}
	return "", 0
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
