package tui

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"

	"tinycode/internal/session"
	"tinycode/pkg/uikit"
)

// pastedBlockRe matches inline pasted-text blocks stored in a user line so the
// conversation can show a compact marker instead of the full pasted content.
var pastedBlockRe = regexp.MustCompile(`(?s)\[Pasted text #(\d+) \+(\d+) lines\]\n.*?\n\[/Pasted text #\d+\]`)

func compactPastedBlocks(s string) string {
	return pastedBlockRe.ReplaceAllString(s, "[Pasted text #$1 +$2 lines]")
}

// imageMarkerName normalizes saved/new image names to "Image #N" for display.
func imageMarkerName(name string) string {
	if name == "" {
		return "Image"
	}
	if strings.HasPrefix(name, "图片") {
		return "Image" + strings.TrimPrefix(name, "图片")
	}
	return name
}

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
	// header 在正文前渲染（如主会话的空态欢迎横幅），必须先于所有行计入
	// 行号，否则点击目标整体错位；子任务面板不设置。
	header         string
	lines          []session.Line
	streamText     string
	streamThinking string
	textPos        int // typewriter offset into streamText
	thinkPos       int // typewriter offset into streamThinking
	busy           bool
	expandedTools  map[int]bool
	// collapsedThinking marks blocks the user folded up; absent = expanded
	// (zcode style: reasoning stays readable), -1 is the streaming block.
	collapsedThinking map[int]bool
	// thinkElapsed is the streaming thinking phase's (live) duration for the
	// "思考 · 持续了 N 秒" header.
	thinkElapsed  time.Duration
	md            *mdState
	width         int
	targets       map[int]toggleLine
	subAgentLines map[int]string
	// subBadges carries the live state of running sub-agent panes so tool
	// lines linked to one render a "运行中" header instead of a finished ✓.
	subBadges map[string]subPaneBadge
	// subMeta carries each delegated run's task text and subagent_type so a
	// task_output line can render as the same agent's card (◈ 子任务).
	subMeta map[string]subMeta
	// frame 是渲染动画帧（renderTick 计数）：运行中卡片与流式思考块的
	// spinner/呼吸色由它驱动；历史内容不使用帧，静止渲染。
	frame int
	// pendingPanes lists running panes with no linked tool line yet (the
	// sub_agent call is still executing); each gets a synthesized live card
	// at the bottom so the run is visible and clickable from dispatch time.
	pendingPanes []string
}

// subPaneBadge is the render-time snapshot of a sub-agent pane.
type subPaneBadge struct {
	id        string
	task      string
	agentType string
	running   bool
	failed    bool
	elapsed   time.Duration
}

// maxThinkingLines caps an expanded thinking block so a very long reasoning
// trace can't dominate the viewport or stall rendering.
const maxThinkingLines = 400

// thinkingLabel renders the zcode-style header of a thinking block:
// "▾ 思考 · 持续了 3 秒" (duration omitted when unknown).
func thinkingLabel(collapsed bool, d time.Duration) string {
	state := "▾"
	if collapsed {
		state = "▸"
	}
	return thinkingLabelText(state, d)
}

// thinkingLabelLive 是流式中思考块的头部：展开时旋转 spinner 取代 ▾，
// 折叠后仍是 ▸（点击可再展开）。时长实时走 HumanDuration。
func thinkingLabelLive(collapsed bool, d time.Duration, frame int) string {
	if collapsed {
		return thinkingLabelText("▸", d)
	}
	spin := lipgloss.NewStyle().Foreground(cAccent).Bold(true).Render(uikit.Frame(frame, uikit.FramesDots))
	return spin + " 思考" + thinkingTextSuffix(d)
}

func thinkingLabelText(state string, d time.Duration) string {
	return state + " 思考" + thinkingTextSuffix(d)
}

func thinkingTextSuffix(d time.Duration) string {
	if d > 0 {
		return " · 持续了 " + uikit.HumanDuration(d)
	}
	return ""
}

// parseDuration parses a persisted Duration string, 0 when empty/invalid.
func parseDuration(s string) time.Duration {
	d, _ := time.ParseDuration(s)
	return d
}

// renderConversation paints session lines plus the streaming block in the
// shared chat style: dot markers, collapsible thinking, tool output trees and
// separators between turns and blocks.
func renderConversation(v convView) string {
	var result []string
	userMark := uikit.Mark("❯", cUser)
	assistantMark := uikit.Mark("✦", cAccent)
	redDot := uikit.Dot(cErr)
	grayDot := uikit.Dot(lipgloss.Color("8"))
	sepStyle := lipgloss.NewStyle().Foreground(cSep)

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
	// separator renders a dim full-width horizontal rule between turns.
	separator := func() {
		width := max(10, vw)
		appendContent(sepStyle.Render(strings.Repeat("─", width)))
	}
	// gap adds breathing room between blocks inside one turn (thinking,
	// answer, each tool execution) so they read as distinct units.
	gap := func() {
		if len(result) > 0 {
			appendContent("")
		}
	}
	// 空态横幅（欢迎页）先于全部会话行渲染并计入行号。
	if v.header != "" {
		appendContent(v.header)
		gap()
	}

	for i, line := range v.lines {
		switch line.Type {
		case "user":
			separator()
			userStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("15")).PaddingLeft(2)
			userText := compactPastedBlocks(line.Content)
			if len(line.Images) > 0 {
				markers := make([]string, 0, len(line.Images))
				for _, img := range line.Images {
					markers = append(markers, "["+imageMarkerName(img.Name)+"]")
				}
				userText = strings.TrimSpace(userText + " " + strings.Join(markers, " "))
			}
			appendContent(userMark + " " + userStyle.Render(userText))
		case "assistant":
			contentWidth := max(20, vw-4)
			assistantStyle := lipgloss.NewStyle().PaddingLeft(2).Width(contentWidth)
			// Thinking happens before the answer is spoken, so it renders above
			// the assistant message. zcode style: the reasoning stays visible
			// under its header until the user collapses it.
			if line.Thinking != "" {
				gap()
				thinkingStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Italic(true).PaddingLeft(2)
				collapsed := v.collapsedThinking[i]
				toggleAt(toggleLine{kind: "thinking", lineIndex: i},
					grayDot+" "+thinkingStyle.Render(thinkingLabel(collapsed, parseDuration(line.Duration))))
				if !collapsed {
					thinkingStyleExpanded := lipgloss.NewStyle().Foreground(cBody).PaddingLeft(4).Width(contentWidth)
					appendContent(thinkingStyleExpanded.Render(uikit.TruncateLines(line.Thinking, maxThinkingLines)))
				}
			}
			rendered := v.md.render(line.Content, contentWidth)
			appendContent(assistantMark + " " + assistantStyle.Render(rendered))
		case "tool":
			gap()
			fileView := isFileTool(line.ToolName) && !line.Failed
			// 收取后台报告的 task_output 行以同一个 agent 身份呈现：卡名、
			// 图标、方框与摘要（类型 · 任务）都用 sub_agent 的，点击同样打开
			// 该 agent 的回放模态框，而不是把结果平铺进对话。
			name, input := line.ToolName, line.ToolInput
			if line.ToolName == "task_output" {
				if id := v.subAgentLines[i]; id != "" {
					name = "sub_agent"
					input = `{"task":"` + id + `"}`
					if meta, ok := v.subMeta[id]; ok && meta.task != "" {
						raw, _ := json.Marshal(map[string]string{"task": meta.task, "subagent_type": meta.agentType})
						input = string(raw)
					}
				}
			}
			card := toolCard{
				Name:     name,
				Input:    input,
				Output:   line.ToolOutput,
				Duration: line.Duration,
				Failed:   line.Failed,
				Expanded: v.expandedTools[i],
				Replay:   v.subAgentLines[i] != "",
				FileView: fileView,
				Frame:    v.frame,
				Width:    vw,
			}
			// A sub_agent card whose run is still streaming shows live state
			// (⟳ 运行中 + elapsed) instead of the finished ✓.
			if badge, ok := v.subBadges[v.subAgentLines[i]]; ok && badge.running {
				card.Running = true
				card.Elapsed = badge.elapsed
			}
			view := card.View()
			// File tool cards are single-row and open the floating viewer on
			// the right; any click on the card goes to that viewer.
			target := toggleLine{kind: "tool", lineIndex: i}
			switch {
			case v.subAgentLines[i] != "":
				target = toggleLine{kind: "subagent", lineIndex: i, paneID: v.subAgentLines[i]}
			case fileView:
				target = toggleLine{kind: "fileview", lineIndex: i}
			}
			if v.targets != nil {
				for r := 0; r < rowsOf(view); r++ {
					v.targets[contentRowNo+r] = target
				}
			}
			appendContent(view)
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
	// Live sub-agent cards: a dispatch whose sub_agent tool call hasn't
	// returned yet has no persisted line, so synthesize one running card per
	// pending pane at the bottom. Clicking it opens the live replay pane
	// immediately instead of staring at the "思考中" dots until completion.
	for _, id := range v.pendingPanes {
		badge, ok := v.subBadges[id]
		if !ok {
			continue
		}
		gap()
		input := map[string]string{"task": badge.task}
		if badge.agentType != "" {
			input["subagent_type"] = badge.agentType
		}
		raw, _ := json.Marshal(input)
		card := toolCard{
			Name:    "sub_agent",
			Input:   string(raw),
			Running: badge.running,
			Failed:  badge.failed,
			Elapsed: badge.elapsed,
			Replay:  true,
			Frame:   v.frame,
			Width:   vw,
		}
		view := card.View()
		target := toggleLine{kind: "subagent", lineIndex: -1, paneID: id}
		if v.targets != nil {
			for r := 0; r < rowsOf(view); r++ {
				v.targets[contentRowNo+r] = target
			}
		}
		appendContent(view)
	}
	// Streaming block: thinking usually arrives first and must stay visible
	// while it streams (typewriter), independent of whether answer text has
	// started. Both blocks are gated on their own content, not on each other.
	if v.streamText != "" || v.streamThinking != "" {
		contentWidth := max(20, vw-4)
		if v.streamThinking != "" {
			gap()
			thinkingStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Italic(true).PaddingLeft(2)
			collapsed := v.collapsedThinking[-1]
			// 流式中的思考块：展开时头部用旋转 spinner 标示"正在思考"，
			// 历史行保持灰点 ▾。
			mark := grayDot + " "
			label := thinkingLabel(collapsed, v.thinkElapsed)
			if v.busy && !collapsed {
				label = thinkingLabelLive(false, v.thinkElapsed, v.frame)
			}
			toggleAt(toggleLine{kind: "thinking", lineIndex: -1},
				mark+thinkingStyle.Render(label))
			if !collapsed {
				thinkingStyleExpanded := lipgloss.NewStyle().Foreground(cBody).PaddingLeft(4).Width(contentWidth)
				appendContent(thinkingStyleExpanded.Render(
					uikit.TruncateLines(uikit.Visible(v.streamThinking, v.thinkPos), maxThinkingLines)))
			}
		}
		if v.streamText != "" {
			rendered := v.md.render(uikit.Visible(v.streamText, v.textPos), contentWidth)
			assistantStyle := lipgloss.NewStyle().PaddingLeft(2).Width(contentWidth)
			appendContent(assistantMark + " " + assistantStyle.Render(rendered))
		}
	} else if v.busy {
		// 忙碌指示：星轨 spinner + 呼吸色，省略号按帧推进。
		gap()
		pulse := uikit.Pulse(v.frame, 2, uikit.RampAccent)
		spin := lipgloss.NewStyle().Foreground(pulse).Bold(true).Render(uikit.Frame(v.frame, uikit.FramesSpark))
		dots := uikit.Frame(v.frame/2+1, uikit.FramesEllipsis)
		appendContent(spin + " " +
			lipgloss.NewStyle().Foreground(lipgloss.Color("140")).Italic(true).PaddingLeft(2).Render("思考中"+dots))
	}
	return strings.Join(result, "\n")
}

// subAgentPane replays one sub-agent run in the same conversation style on the
// right side of the main view. It accumulates completed blocks in lines plus a
// streaming tail while the sub-agent runs.
type subAgentPane struct {
	id   string
	task string
	// agentType is the subagent_type the run was dispatched with ("" =
	// default), shown in the pane title and the running card.
	agentType string

	lines          []session.Line
	streamText     string
	streamThinking string
	textPos        int
	thinkPos       int
	running        bool
	tickCount      int
	// bg marks a run dispatched with run_in_background: it outlives the
	// dispatching agent turn, so turn-end must not force-finalize the pane.
	bg bool
	// failed records an error event so the running card can show ✕.
	failed bool
	// started drives the live "运行中 Ns" elapsed display.
	started time.Time

	expandedTools     map[int]bool
	collapsedThinking map[int]bool
	md                mdState

	vp          viewport.Model
	targets     map[int]toggleLine
	lastContent string
}

func newSubAgentPane(id, task string) *subAgentPane {
	return &subAgentPane{
		id:                id,
		task:              task,
		expandedTools:     make(map[int]bool),
		collapsedThinking: make(map[int]bool),
	}
}

// view assembles the convView for this pane.
func (p *subAgentPane) view(width int) convView {
	return convView{
		lines:             p.lines,
		streamText:        p.streamText,
		streamThinking:    p.streamThinking,
		textPos:           p.textPos,
		thinkPos:          p.thinkPos,
		busy:              p.running,
		expandedTools:     p.expandedTools,
		collapsedThinking: p.collapsedThinking,
		md:                &p.md,
		width:             width,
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
	delete(p.collapsedThinking, -1)
}

// advance moves the pane's typewriter effects one tick forward; it reports
// whether anything could still change on a later tick.
func (p *subAgentPane) advance() {
	if !p.running {
		return
	}
	p.tickCount++
	p.textPos = uikit.Reveal(p.streamText, p.textPos)
	p.thinkPos = uikit.Reveal(p.streamThinking, p.thinkPos)
}

// applyEvent folds one sub-agent event into the pane.
func (p *subAgentPane) applyEvent(width int, ev subAgentEvent) {
	switch ev.Kind {
	case "start":
		p.running = true
		p.bg = ev.Background
		p.agentType = ev.AgentType
		p.started = time.Now()
		p.lines = append(p.lines, session.Line{Type: "user", Content: ev.Task})
	case "thinking":
		p.streamThinking += ev.Text
	case "text":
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
		p.failed = true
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
	AgentType  string `json:"agentType,omitempty"`
	Text       string `json:"text,omitempty"`
	ToolName   string `json:"toolName,omitempty"`
	ToolInput  string `json:"toolInput,omitempty"`
	ToolOutput string `json:"toolOutput,omitempty"`
	Failed     bool   `json:"failed,omitempty"`
	Background bool   `json:"bg,omitempty"`
}

func parseSubAgentEvent(raw string) (subAgentEvent, bool) {
	var ev subAgentEvent
	if err := json.Unmarshal([]byte(raw), &ev); err != nil || ev.ID == "" {
		return ev, false
	}
	return ev, true
}
