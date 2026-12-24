package tui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"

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
	// expandedThinking marks blocks the user opened; absent = collapsed
	// (thinking is folded by default), -1 is the streaming block.
	expandedThinking map[int]bool
	// expandedProcess overrides the per-turn process fold: absent = expanded
	// only while the turn is actively running, collapsed otherwise.
	expandedProcess map[int]bool
	// thinkElapsed is the streaming thinking phase's (live) duration for the
	// "思考 · 持续了 N 秒" header.
	thinkElapsed  time.Duration
	md            *uikit.Markdown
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

// convSegment is a render unit: either one complete user/agent turn or a
// standalone directive line (slash/clear/compact).
type convSegment struct {
	start, end int
	single     bool
}

func isTurnBoundary(t string) bool {
	return t == "user" || t == "slash" || t == "clear" || t == "compact"
}

// splitConvSegments partitions session lines into turns and standalone lines.
func splitConvSegments(lines []session.Line) []convSegment {
	var segs []convSegment
	for i := 0; i < len(lines); {
		switch lines[i].Type {
		case "slash", "clear", "compact":
			segs = append(segs, convSegment{start: i, end: i + 1, single: true})
			i++
		default:
			j := i + 1
			for j < len(lines) && !isTurnBoundary(lines[j].Type) {
				// Consecutive standalone assistant replies (no user line between,
				// e.g. filler history) are separate turns, not one long process.
				if lines[j].Type == "assistant" && lines[j-1].Type == "assistant" && strings.TrimSpace(lines[j-1].Content) != "" {
					break
				}
				j++
			}
			segs = append(segs, convSegment{start: i, end: j})
			i = j
		}
	}
	return segs
}

// turnFinalIndex returns the line index of the turn's final conclusion: the
// last assistant line with non-empty content, after every tool call. -1 when
// the turn is still in progress or ended without a conclusion.
func turnFinalIndex(lines []session.Line, start, end int) int {
	lastAssistant, lastTool := -1, -1
	for i := start; i < end; i++ {
		switch lines[i].Type {
		case "assistant":
			lastAssistant = i
		case "tool":
			lastTool = i
		}
	}
	if lastAssistant >= 0 && lastAssistant > lastTool && strings.TrimSpace(lines[lastAssistant].Content) != "" {
		return lastAssistant
	}
	return -1
}

// turnHasProcess reports whether a turn has intermediate blocks worth folding:
// tools, non-final assistant output, or thinking blocks.
func turnHasProcess(lines []session.Line, start, end int) bool {
	finalIdx := turnFinalIndex(lines, start, end)
	for i := start; i < end; i++ {
		l := lines[i]
		switch l.Type {
		case "tool":
			return true
		case "assistant":
			if i != finalIdx && (l.Thinking != "" || strings.TrimSpace(l.Content) != "") {
				return true
			}
			if i == finalIdx && l.Thinking != "" {
				return true
			}
		}
	}
	return false
}

// lastTurnStart reports the start line of the newest non-single turn, used to
// clear its explicit process-fold override when execution finishes.
func lastTurnStart(lines []session.Line) (int, bool) {
	segs := splitConvSegments(lines)
	for i := len(segs) - 1; i >= 0; i-- {
		if !segs[i].single {
			return segs[i].start, true
		}
	}
	return 0, false
}

// lastProcessTurn finds the newest turn with a process fold (for empty-input
// Enter toggling). It returns the group id, default expansion (always folded
// once idle) and whether one exists.
func lastProcessTurn(lines []session.Line) (int, bool, bool) {
	segs := splitConvSegments(lines)
	for i := len(segs) - 1; i >= 0; i-- {
		seg := segs[i]
		if seg.single {
			continue
		}
		if turnHasProcess(lines, seg.start, seg.end) {
			return seg.start, false, true
		}
	}
	return 0, false, false
}

// indentLines prefixes every rendered row with prefix.
func indentLines(s, prefix string) string {
	if prefix == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

// parseDuration parses a persisted Duration string, 0 when empty/invalid.
func parseDuration(s string) time.Duration {
	d, _ := time.ParseDuration(s)
	return d
}

// renderConversation paints session lines plus the streaming block in the
// shared chat style: dot markers, per-turn collapsible process folds (thinking,
// intermediate output and tool calls), final answers outside the fold, and
// separators between turns.
func renderConversation(v convView) string {
	var result []string

	// contentRow tracks the cumulative viewport ROW index. Toggle targets must
	// be keyed by rows as the viewport actually displays them: bubbles'
	// viewport soft-wraps any content line wider than its width into multiple
	// rows, so counting only "\n" shifts every toggle below a wide line.
	vw := v.width
	contentRowNo := 0
	rowsOf := func(s string) int { return uikit.Rows(s, vw) }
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
		appendContent(uikit.Separator(vw))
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

	renderUser := func(line session.Line) {
		separator()
		userText := compactPastedBlocks(line.Content)
		if len(line.Images) > 0 {
			markers := make([]string, 0, len(line.Images))
			for _, img := range line.Images {
				markers = append(markers, "["+imageMarkerName(img.Name)+"]")
			}
			userText = strings.TrimSpace(userText + " " + strings.Join(markers, " "))
		}
		appendContent(uikit.UserMessage{Text: userText, Width: vw}.View())
	}

	renderAssistantContent := func(content string) {
		if strings.TrimSpace(content) == "" {
			return
		}
		contentWidth := uikit.AssistantContentWidth(vw)
		rendered := v.md.Render(content, contentWidth)
		appendContent(uikit.AssistantMessage{Body: rendered, Width: vw}.View())
	}

	renderThinkingBlock := func(thinking string, d time.Duration, key int) {
		expanded := v.expandedThinking[key]
		block := uikit.ThinkingBlock{
			Text:     thinking,
			Expanded: expanded,
			Duration: d,
			Width:    vw,
		}
		toggleAt(toggleLine{kind: "thinking", lineIndex: key}, block.HeaderLine())
		if body := block.Body(); body != "" {
			appendContent(body)
		}
	}

	renderStreamingThinking := func() {
		expanded := v.expandedThinking[-1]
		block := uikit.ThinkingBlock{
			Text:     uikit.Visible(v.streamThinking, v.thinkPos),
			Expanded: expanded,
			Duration: v.thinkElapsed,
			Live:     v.busy,
			Frame:    v.frame,
			Width:    vw,
		}
		toggleAt(toggleLine{kind: "thinking", lineIndex: -1}, block.HeaderLine())
		if body := block.Body(); body != "" {
			appendContent(body)
		}
	}

	renderToolLine := func(line session.Line, i int) {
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
			Width:    max(20, vw-2),
		}
		// A sub_agent card whose run is still streaming shows live state
		// (⟳ 运行中 + elapsed) instead of the finished ✓.
		if badge, ok := v.subBadges[v.subAgentLines[i]]; ok && badge.running {
			card.Running = true
			card.Elapsed = badge.elapsed
		}
		view := indentLines(card.View(), uikit.SessionIndent)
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
	}

	renderStandalone := func(line session.Line, i int) {
		switch line.Type {
		case "slash":
			gap()
			appendContent(uikit.NoticeLine(line.Content))
		case "system":
			gap()
			appendContent(uikit.SystemLine(line.Content))
		case "clear":
			gap()
			appendContent(uikit.EventTitle("--- session cleared ---"))
		case "compact":
			gap()
			appendContent(uikit.EventTitle("--- conversation compacted ---"))
			appendContent(uikit.SystemBlock(line.Content, vw))
		case "error":
			gap()
			appendContent(uikit.ErrorLine(line.Content))
		case "changes":
			gap()
			card := changesCardFromJSON(line.Content, max(20, vw-2)).View()
			appendContent(indentLines(card, uikit.SessionIndent))
		case "pending":
			gap()
			card := fileCard{Path: pendingPathFromDiff(line.Content), Diff: line.Content,
				Expanded: v.expandedTools[i], Width: max(20, vw-2)}.View()
			view := indentLines(card, uikit.SessionIndent)
			// The whole card is clickable (expand/collapse the diff box);
			// register every row it occupies.
			target := toggleLine{kind: "pending", lineIndex: i}
			if v.targets != nil {
				for r := 0; r < rowsOf(view); r++ {
					v.targets[contentRowNo+r] = target
				}
			}
			appendContent(view)
		}
	}

	// renderTurn paints one user/agent turn: the user message, an overall
	// collapsible process fold (thinking + intermediate output + tool calls),
	// then the final conclusion outside the fold followed by turn metadata.
	renderTurn := func(seg convSegment, attachStream bool) {
		start, end := seg.start, seg.end
		if start < end && v.lines[start].Type == "user" {
			renderUser(v.lines[start])
		}
		finalIdx := turnFinalIndex(v.lines, start, end)
		thinkCount, textCount, toolCount := 0, 0, 0
		hasProcess := false
		for i := start; i < end; i++ {
			l := v.lines[i]
			switch l.Type {
			case "assistant":
				if i == finalIdx {
					if l.Thinking != "" {
						thinkCount++
						hasProcess = true
					}
					continue
				}
				if l.Thinking != "" {
					thinkCount++
					hasProcess = true
				}
				if strings.TrimSpace(l.Content) != "" {
					textCount++
					hasProcess = true
				}
			case "tool":
				toolCount++
				hasProcess = true
			}
		}
		if attachStream && v.streamThinking != "" {
			thinkCount++
			hasProcess = true
		}
		gid := start
		// 过程块只在执行中途默认展开；执行结束（无论是否拿到最终结论）都折叠，
		// 用户仍可点击或按 Enter 手动展开查看。显式覆盖仅在运行期保留。
		running := attachStream && v.busy && finalIdx < 0
		expanded := running
		if v.expandedProcess != nil {
			if val, ok := v.expandedProcess[gid]; ok {
				expanded = val
			}
		}
		if hasProcess {
			gap()
			var parts []string
			if thinkCount > 0 {
				parts = append(parts, fmt.Sprintf("思考 %d", thinkCount))
			}
			if textCount > 0 {
				parts = append(parts, fmt.Sprintf("输出 %d", textCount))
			}
			if toolCount > 0 {
				parts = append(parts, fmt.Sprintf("工具 %d", toolCount))
			}
			fold := uikit.ProcessFold{
				Expanded: expanded,
				Running:  running,
				Parts:    parts,
				Frame:    v.frame,
			}
			toggleAt(toggleLine{kind: "process", lineIndex: gid, expanded: expanded}, fold.HeaderLine())
			if expanded {
				first := true
				itemGap := func() {
					if !first {
						gap()
					}
					first = false
				}
				for i := start; i < end; i++ {
					l := v.lines[i]
					switch l.Type {
					case "assistant":
						if i == finalIdx {
							if l.Thinking != "" {
								itemGap()
								renderThinkingBlock(l.Thinking, parseDuration(l.Duration), i)
							}
							continue
						}
						hasThink := l.Thinking != ""
						hasText := strings.TrimSpace(l.Content) != ""
						if !hasThink && !hasText {
							continue
						}
						itemGap()
						if hasThink {
							renderThinkingBlock(l.Thinking, parseDuration(l.Duration), i)
						}
						if hasText {
							renderAssistantContent(l.Content)
						}
					case "tool":
						itemGap()
						renderToolLine(l, i)
					}
				}
				if attachStream && v.streamThinking != "" {
					itemGap()
					renderStreamingThinking()
				}
			}
		}
		for i := start; i < end; i++ {
			l := v.lines[i]
			switch l.Type {
			case "user", "tool":
				continue
			case "assistant":
				if i != finalIdx {
					continue
				}
				gap()
				renderAssistantContent(l.Content)
			default:
				renderStandalone(l, i)
			}
		}
		if attachStream && v.streamText != "" {
			gap()
			renderAssistantContent(uikit.Visible(v.streamText, v.textPos))
		}
		if attachStream && v.busy && v.streamText == "" && v.streamThinking == "" {
			// 忙碌指示：星轨 spinner + 呼吸色，省略号按帧推进。
			gap()
			appendContent(uikit.BusyLine(v.frame, "思考中"))
		}
	}

	segments := splitConvSegments(v.lines)
	attachIdx := -1
	if v.busy || v.streamText != "" || v.streamThinking != "" {
		if n := len(segments); n > 0 && !segments[n-1].single {
			attachIdx = n - 1
		} else {
			segments = append(segments, convSegment{start: len(v.lines), end: len(v.lines)})
			attachIdx = len(segments) - 1
		}
	}
	for i, seg := range segments {
		if seg.single {
			renderStandalone(v.lines[seg.start], seg.start)
			continue
		}
		renderTurn(seg, i == attachIdx)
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

	expandedTools    map[int]bool
	expandedThinking map[int]bool
	expandedProcess  map[int]bool
	md               uikit.Markdown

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
		expandedProcess:  make(map[int]bool),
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
		expandedTools:    p.expandedTools,
		expandedThinking: p.expandedThinking,
		expandedProcess:  p.expandedProcess,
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
		if gid, ok := lastTurnStart(p.lines); ok {
			delete(p.expandedProcess, gid)
		}
	case "done":
		p.finalize()
		p.running = false
		if gid, ok := lastTurnStart(p.lines); ok {
			delete(p.expandedProcess, gid)
		}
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
