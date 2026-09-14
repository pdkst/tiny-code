package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"

	"tiny-code/internal/session"
)

// mdState is a per-conversation markdown renderer with a content cache.
// Session history is immutable, so repaints hit the cache instead of
// re-running glamour (the hottest path on long sessions).
type mdState struct {
	width    int
	cache    map[string]string
	renderer *glamour.TermRenderer
}

func (s *mdState) render(content string, width int) string {
	if content == "" {
		return ""
	}
	if s.cache == nil || s.width != width {
		s.cache = make(map[string]string)
		s.width = width
		s.renderer = nil
	}
	if rendered, ok := s.cache[content]; ok {
		return rendered
	}
	if s.renderer == nil {
		renderer, err := glamour.NewTermRenderer(
			glamour.WithStyles(styles.DarkStyleConfig),
			glamour.WithWordWrap(width),
		)
		if err != nil {
			return content
		}
		s.renderer = renderer
	}
	rendered, err := s.renderer.Render(content)
	if err != nil {
		return content
	}
	rendered = strings.TrimSpace(rendered)
	// Crude size cap: drop the cache rather than growing without bound.
	if len(s.cache) >= 512 {
		s.cache = make(map[string]string)
	}
	s.cache[content] = rendered
	return rendered
}

// convView is everything renderConversation needs to paint one conversation
// (the main chat or a sub-agent pane) in the shared message style.
type convView struct {
	lines            []session.Line
	streamText       string
	streamThinking   string
	textPos          int // typewriter offset into streamText
	thinkPos         int // typewriter offset into streamThinking
	busy             bool
	thinkPhase       int
	expandedTools    map[int]bool
	expandedThinking map[int]bool
	md               *mdState
	width            int
	// targets, when non-nil, receives clickable toggle rows keyed by viewport
	// row index (post soft-wrap), mirroring Model.toggleTargets.
	targets map[int]toggleLine
	// subAgentLines maps tool line indexes to sub-agent pane ids; those lines
	// become clickable to open the matching sub-agent pane.
	subAgentLines map[int]string
}

// maxThinkingLines caps an expanded thinking block so a very long reasoning
// trace can't dominate the viewport or stall rendering.
const maxThinkingLines = 400

// renderConversation paints session lines plus the streaming block in the
// shared chat style: dot markers, collapsible thinking, tool output trees and
// separators between turns and blocks.
func renderConversation(v convView) string {
	var result []string
	whiteDot := lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Render("●")
	redDot := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render("●")
	grayDot := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render("●")
	sepStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("8"))

	// contentRow tracks the cumulative viewport ROW index. Toggle targets must
	// be keyed by rows as the viewport actually displays them: bubbles'
	// viewport soft-wraps any content line wider than its width into multiple
	// rows, so counting only "\n" shifts every toggle below a wide line.
	vw := v.width
	contentRowNo := 0
	rowsOf := func(s string) int {
		rows := 0
		for _, seg := range strings.Split(s, "\n") {
			if vw <= 0 || lipgloss.Width(seg) <= vw {
				rows++
				continue
			}
			wrapped := lipgloss.NewStyle().Width(vw).MaxWidth(vw).Render(seg)
			rows += strings.Count(wrapped, "\n") + 1
		}
		return rows
	}
	appendContent := func(s string) {
		result = append(result, s)
		contentRowNo += rowsOf(s)
	}
	// toggleAt records a toggle target at the last row that the string will
	// occupy, before any further content is appended.
	toggleAt := func(target toggleLine, s string) {
		rows := rowsOf(s)
		result = append(result, s)
		if v.targets != nil {
			v.targets[contentRowNo+rows-1] = target
		}
		contentRowNo += rows
	}
	// separator renders a dim horizontal rule used between conversation turns.
	separator := func() {
		width := max(10, vw/2)
		appendContent(sepStyle.Render(strings.Repeat("─", width)))
	}
	// gap adds breathing room between blocks inside one turn (thinking,
	// answer, each tool execution) so they read as distinct units.
	gap := func() {
		if len(result) > 0 {
			appendContent("")
		}
	}

	for i, line := range v.lines {
		switch line.Type {
		case "user":
			separator()
			userStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("15")).PaddingLeft(2)
			appendContent(whiteDot + " " + userStyle.Render(line.Content))
		case "assistant":
			contentWidth := max(20, vw-4)
			assistantStyle := lipgloss.NewStyle().PaddingLeft(2).Width(contentWidth)
			// Thinking happens before the answer is spoken, so it renders above
			// the assistant message (and can be collapsed back to its label).
			if line.Thinking != "" {
				gap()
				thinkingStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(2)
				state := "▸"
				if v.expandedThinking[i] {
					state = "▾"
				}
				label := fmt.Sprintf("%s thinking · %d lines", state, strings.Count(line.Thinking, "\n")+1)
				toggleAt(toggleLine{kind: "thinking", lineIndex: i}, grayDot+" "+thinkingStyle.Render(label))
				if v.expandedThinking[i] {
					thinkingStyleExpanded := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(4).Width(contentWidth)
					appendContent(thinkingStyleExpanded.Render(truncateOutput(line.Thinking, maxThinkingLines)))
				}
			}
			rendered := v.md.render(line.Content, contentWidth)
			appendContent(whiteDot + " " + assistantStyle.Render(rendered))
		case "tool":
			gap()
			fileView := isFileTool(line.ToolName) && !line.Failed
			card := toolCard{
				Name:     line.ToolName,
				Input:    line.ToolInput,
				Output:   line.ToolOutput,
				Duration: line.Duration,
				Failed:   line.Failed,
				Expanded: v.expandedTools[i],
				Replay:   v.subAgentLines[i] != "",
				FileView: fileView,
				Width:    vw,
			}.View()
			// The whole card is clickable (expand/collapse, open the sub-agent
			// pane, or open the floating file viewer); register every row it
			// occupies.
			target := toggleLine{kind: "tool", lineIndex: i}
			switch {
			case v.subAgentLines[i] != "":
				target = toggleLine{kind: "subagent", lineIndex: i}
			case fileView:
				target = toggleLine{kind: "fileview", lineIndex: i}
			}
			if v.targets != nil {
				for r := 0; r < rowsOf(card); r++ {
					v.targets[contentRowNo+r] = target
				}
			}
			appendContent(card)
		case "slash":
			gap()
			appendContent(lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Render(line.Content))
		case "system":
			gap()
			appendContent(grayDot + " " + lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(2).Render(line.Content))
		case "clear":
			gap()
			appendContent(lipgloss.NewStyle().Foreground(lipgloss.Color("14")).Render("--- session cleared ---"))
		case "compact":
			gap()
			appendContent(lipgloss.NewStyle().Foreground(lipgloss.Color("14")).Render("--- conversation compacted ---"))
			appendContent(lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(2).Width(max(20, vw-4)).Render(line.Content))
		case "error":
			gap()
			appendContent(redDot + " " + styleError.PaddingLeft(2).Render(line.Content))
		case "changes":
			gap()
			appendContent(changesCardFromJSON(line.Content, vw).View())
		case "pending":
			gap()
			card := fileCard{Path: pendingPathFromDiff(line.Content), Diff: line.Content,
				Expanded: v.expandedTools[i], Width: vw}.View()
			// The whole card is clickable (expand/collapse the diff box);
			// register every row it occupies.
			target := toggleLine{kind: "pending", lineIndex: i}
			if v.targets != nil {
				for r := 0; r < rowsOf(card); r++ {
					v.targets[contentRowNo+r] = target
				}
			}
			appendContent(card)
		}
	}
	// Streaming block: thinking usually arrives first and must stay visible
	// while it streams (typewriter), independent of whether answer text has
	// started. Both blocks are gated on their own content, not on each other.
	if v.streamText != "" || v.streamThinking != "" {
		contentWidth := max(20, vw-4)
		if v.streamThinking != "" {
			gap()
			thinkingStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(2)
			state := "▸"
			if v.expandedThinking[-1] {
				state = "▾"
			}
			revealed := visibleSlice(v.streamThinking, v.thinkPos)
			label := fmt.Sprintf("%s thinking · %d lines", state, strings.Count(revealed, "\n")+1)
			toggleAt(toggleLine{kind: "thinking", lineIndex: -1}, grayDot+" "+thinkingStyle.Render(label))
			if v.expandedThinking[-1] {
				thinkingStyleExpanded := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(4).Width(contentWidth)
				appendContent(thinkingStyleExpanded.Render(truncateOutput(revealed, maxThinkingLines)))
			}
		}
		if v.streamText != "" {
			rendered := v.md.render(visibleSlice(v.streamText, v.textPos), contentWidth)
			assistantStyle := lipgloss.NewStyle().PaddingLeft(2).Width(contentWidth)
			appendContent(whiteDot + " " + assistantStyle.Render(rendered))
		}
	} else if v.busy {
		gap()
		dots := strings.Repeat(".", v.thinkPhase+1)
		appendContent(grayDot + " " + styleDim.PaddingLeft(2).Render("thinking"+dots))
	}
	return strings.Join(result, "\n")
}

// subAgentPane replays one sub-agent run in the same conversation style on the
// right side of the main view. It accumulates completed blocks in lines plus a
// streaming tail while the sub-agent runs.
type subAgentPane struct {
	id   string
	task string

	lines          []session.Line
	streamText     string
	streamThinking string
	textPos        int
	thinkPos       int
	running        bool
	thinkPhase     int
	tickCount      int

	expandedTools    map[int]bool
	expandedThinking map[int]bool
	md               mdState

	vp          viewport.Model
	targets     map[int]toggleLine
	lastContent string
}

func newSubAgentPane(id, task string) *subAgentPane {
	return &subAgentPane{
		id:               id,
		task:             task,
		expandedTools:    make(map[int]bool),
		expandedThinking: make(map[int]bool),
	}
}

// view assembles the convView for this pane.
func (p *subAgentPane) view(width int) convView {
	return convView{
		lines:            p.lines,
		streamText:       p.streamText,
		streamThinking:   p.streamThinking,
		textPos:          p.textPos,
		thinkPos:         p.thinkPos,
		busy:             p.running,
		thinkPhase:       p.thinkPhase,
		expandedTools:    p.expandedTools,
		expandedThinking: p.expandedThinking,
		md:               &p.md,
		width:            width,
	}
}

// repaint re-renders the pane content into its viewport, preserving the user's
// scroll position unless they were already at the bottom.
func (p *subAgentPane) repaint(width int, force bool) {
	if p.vp.Height <= 0 {
		return // not laid out yet (pane never opened)
	}
	p.targets = make(map[int]toggleLine)
	v := p.view(width)
	v.targets = p.targets
	content := renderConversation(v)
	if !force && content == p.lastContent {
		return
	}
	atBottom := p.vp.AtBottom()
	p.lastContent = content
	p.vp.SetContent(content)
	if atBottom || force {
		p.vp.GotoBottom()
	}
}

// finalize folds the streaming tail into a completed assistant line.
func (p *subAgentPane) finalize() {
	if p.streamText != "" || p.streamThinking != "" {
		p.lines = append(p.lines, session.Line{
			Type:     "assistant",
			Content:  p.streamText,
			Thinking: p.streamThinking,
		})
		p.streamText = ""
		p.streamThinking = ""
		p.textPos = 0
		p.thinkPos = 0
	}
	delete(p.expandedThinking, -1)
}

// advance moves the pane's typewriter effects one tick forward; it reports
// whether anything could still change on a later tick.
func (p *subAgentPane) advance() {
	if !p.running {
		return
	}
	p.tickCount++
	if p.streamText == "" && p.streamThinking == "" && p.tickCount%4 == 0 {
		p.thinkPhase = (p.thinkPhase + 1) % 3
	}
	p.textPos = revealPos(p.streamText, p.textPos)
	p.thinkPos = revealPos(p.streamThinking, p.thinkPos)
}

// applyEvent folds one sub-agent event into the pane.
func (p *subAgentPane) applyEvent(width int, ev subAgentEvent) {
	switch ev.Kind {
	case "start":
		p.running = true
		p.lines = append(p.lines, session.Line{Type: "user", Content: ev.Task})
	case "thinking":
		if p.streamThinking == "" {
			p.expandedThinking[-1] = true
		}
		p.streamThinking += ev.Text
	case "text":
		if p.streamText == "" && p.streamThinking != "" {
			p.expandedThinking[-1] = false
		}
		p.streamText += ev.Text
	case "tool":
		p.finalize()
		p.lines = append(p.lines, session.Line{
			Type:       "tool",
			ToolName:   ev.ToolName,
			ToolInput:  ev.ToolInput,
			ToolOutput: ev.ToolOutput,
			Failed:     ev.Failed,
		})
	case "error":
		p.finalize()
		p.lines = append(p.lines, session.Line{Type: "error", Content: ev.Text})
		p.running = false
	case "done":
		p.finalize()
		p.running = false
	}
	p.repaint(width, false)
}

// subAgentEvent is the wire format for sub-agent progress, tunneled through
// the streaming emit channel with a "\x00subagent:" prefix (same trick as the
// thinking marker) so no new plumbing between agent and TUI is needed.
type subAgentEvent struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // start | thinking | text | tool | error | done
	Task       string `json:"task,omitempty"`
	Text       string `json:"text,omitempty"`
	ToolName   string `json:"toolName,omitempty"`
	ToolInput  string `json:"toolInput,omitempty"`
	ToolOutput string `json:"toolOutput,omitempty"`
	Failed     bool   `json:"failed,omitempty"`
}

func parseSubAgentEvent(raw string) (subAgentEvent, bool) {
	var ev subAgentEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil || ev.ID == "" {
		return ev, false
	}
	return ev, true
}
