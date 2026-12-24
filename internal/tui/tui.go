package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	"tinycode/internal/agent"
	"tinycode/internal/config"
	"tinycode/internal/safety"
	"tinycode/internal/session"
	"tinycode/internal/slash"
	"tinycode/internal/tools"
	"tinycode/pkg/uikit"
)

const (
	maxSuggestions  = 10
	statusBarHeight = 1
	inputBoxHeight  = 3
)

// Shared styles for list rendering (avoid re-creating per render cycle)
var (
	styleSelected = lipgloss.NewStyle().Foreground(lipgloss.Color("141")).Bold(true)
	styleItem     = lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	styleCurrent  = lipgloss.NewStyle().Foreground(lipgloss.Color("81"))
	styleDim      = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	styleBold     = lipgloss.NewStyle().Bold(true)
	styleLabel    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("141"))
	styleHint     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	styleError    = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	styleInfo     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
)

var modeList = []string{"read", "write", "plan", "bypass"}

type Runner interface {
	Run(context.Context, *session.State, string, func(agent.ToolCall), func(string) error) error
	Continue(context.Context, *session.State, func(agent.ToolCall), func(string) error) error
	// Compact summarizes and truncates the conversation (/compact).
	Compact(context.Context, *session.State) (string, error)
}

// attachmentRunner is implemented by runners that accept pasted-text/image
// attachments (agent.Agent). Others fall back to plain Run.
type attachmentRunner interface {
	RunWithAttachments(context.Context, *session.State, string, agent.Attachments, func(agent.ToolCall), func(string) error) error
}

type SessionManager interface {
	LoadOrCreate(mode, model, workspace string) (*session.Session, error)
	NewSession(mode, model, workspace string) (*session.Session, error)
	SwitchSession(id string) (*session.Session, error)
	AppendLine(line session.Line) error
	ClearCurrent() error
	ListSessions() ([]session.Session, error)
	Current() *session.Session
	CurrentLines() []session.Line
	UpdateMode(mode string) error
	RenameCurrent(name string) error
	PersistCurrent() error
	LastLines(n int) []session.Line
	// SetSubTrace attaches a finished sub-agent's replay trail to the line at
	// idx, persisting immediately when the session is already on disk.
	SetSubTrace(idx int, trace []session.Line) error
}

type SessionStore interface {
	Save(*session.State) error
}

type FileApplier interface {
	ApplyWrite(path string, content string) error
}

type ModeSetter interface {
	SetMode(mode string)
}

type Model struct {
	ctx     context.Context
	runner  Runner
	manager SessionManager
	store   SessionStore
	applier FileApplier
	state   *session.State
	cfg     *config.Config
	input   textinput.Model
	// Pending prompt attachments (clipboard images / pasted text blocks),
	// consumed by the next startAgent submission.
	attachments []pendingAttachment
	attachSeq   int
	viewport    viewport.Model
	status      string
	statusState string // 状态栏活动徽章："" | running | compacting | interrupted | error
	width       int
	height      int
	cancel      context.CancelFunc
	busy        bool
	interrupted bool
	events      chan tea.Msg
	pending     *tools.PendingWrite
	overlay     overlay
	mdRenderer  *glamour.TermRenderer
	mdWidth     int
	// Session selection
	sessionList  []session.Session
	sessionIndex int
	// Mode selection
	modeIndex int
	// Model selection
	modelIndex int
	// Endpoint model picker (/models): live list fetched from the provider's
	// /models endpoint, with loading/error state while the fetch runs.
	endpointModels  []config.ModelInfo
	endpointErr     string
	endpointLoading bool
	endpointIndex   int
	// Agent persona selection
	agentIndex int
	// Provider config sub-state
	configStep     int // 0=inactive, 1=selecting provider, 2=entering base URL, 3=entering API key
	configProvider string
	providerIndex  int
	// Slash completion
	slashSuggestions []slash.Suggestion
	slashIndex       int
	slashOpen        bool
	lastSlashInput   string // track previous input to avoid unnecessary refresh
	slashRender      string // cached rendered string
	completionKind   string // "slash" | "file" | "skill" — which popup flavor is open
	// fileIdx caches the workspace file walk for @mention completion.
	fileIdx *fileIndex
	// skillIdx caches discovered skills for $/¥ skill mention completion.
	skillIdx *skillIndex
	// Tool expansion
	expandedTools   map[int]bool
	currentResponse string
	// Thinking display: blocks are collapsed by default; the map marks blocks
	// the user expanded.
	expandedThinking map[int]bool
	expandedProcess  map[int]bool
	thinkingContent  string
	// Thinking phase timing for the "思考 · 持续了 N 秒" header: the clock
	// starts at the segment's first thinking chunk and freezes when answer
	// text starts (or the segment is flushed into history).
	thinkingStart   time.Time
	thinkingElapsed time.Duration
	// Clickable toggle targets: viewport content line -> toggle kind
	toggleTargets map[int]toggleLine
	// Typewriter effect (byte offsets, always snapped to rune boundaries)
	typewriterPos         int
	thinkingTypewriterPos int
	tickCount             int
	// Markdown render cache keyed by content, valid for one width
	md uikit.Markdown
	// Last content pushed into the viewport (skip redundant re-wraps)
	lastViewport string
	// Pending write overlay
	pendingIndex int
	// Floating panes over the right side of the terminal: sub-agent replays
	// (one per delegated run) and the file viewer opened from file tool cards.
	// Panes hover above the conversation; the main viewport keeps full width.
	subPanes       map[string]*subAgentPane
	subAgentByLine map[int]string // session line index -> sub-agent pane id
	activeSub      string         // pane id currently displayed ("" = none)
	fileView       *fileViewPane  // file tool viewer ("" activeSub equivalent)
	// subMeta 记录每个子任务 id 的任务文本与 subagent_type（来自派发行输入），
	// 让 task_output 结果卡以同一个 agent 身份渲染摘要。
	subMeta map[string]subMeta
	// subLinkLen 缓存已建立行关联时的行数：行数没变就不重扫历史。
	subLinkLen int
	// Workspace changes observed during the current agent turn, summarized in
	// a card when the run finishes.
	turnChanges   []changeEntry
	turnChangeIdx map[string]int
	// mouseJunkActive tracks an SGR mouse report whose ESC was parsed
	// separately, so its remaining chunks can be swallowed before typing.
	mouseJunkActive bool
	// mouseJunkAt stamps when mouseJunkActive was set: the state only
	// bridges chunks of one split sequence (they arrive within
	// milliseconds), so an expired state must not eat later user typing
	// that merely looks like a sequence fragment.
	mouseJunkAt time.Time
	// mouseEnabled reports whether the TUI captures mouse events. Turning it
	// off (/mouse) releases the terminal's native select/copy.
	mouseEnabled bool
	// Message queue: submissions typed while the agent is busy are sent one
	// per finished turn instead of being dropped (Claude Code semantics).
	queue []string
	// Input history (in-memory, newest last). An empty input recalls entries
	// with ↑/↓; historyDraft preserves what was typed when browsing started.
	history      []string
	historyIdx   int
	historyDraft string
	// lastEscAt backs the double-Esc "clear input" shortcut.
	lastEscAt time.Time
	// todos feeds the status-bar badge and the Ctrl+T task-list overlay.
	todos *tools.TodoStore
}

type outputMsg string
type errMsg struct{ err error }
type doneMsg struct{}
type toolMsg struct{ call agent.ToolCall }
type sessionsLoadedMsg struct{ sessions []session.Session }
type renderTickMsg time.Time
type copyErrMsg string
type compactMsg struct {
	summary string
	from    int // message count before compaction
	err     error
}
type memoryEditedMsg struct{ err error }

// endpointModelsMsg carries the result of a provider /models fetch:
// save=true merges into models.json, false updates the picker overlay.
type endpointModelsMsg struct {
	models []config.ModelInfo
	err    error
	save   bool
}

// toggleLine identifies a clickable toggle in the rendered viewport content.
// lineIndex is the session line index, or -1 for the streaming-thinking toggle
// and for synthesized live sub-agent cards (which carry paneID instead).
type toggleLine struct {
	kind      string // "process" | "thinking" | "tool" | "pending" | "subagent" | "fileview"
	lineIndex int
	paneID    string // sub-agent pane id for synthesized cards (lineIndex = -1)
	expanded  bool   // effective expanded state at render time (process fold)
}

func NewModel(ctx context.Context, runner Runner, manager SessionManager, store SessionStore, applier FileApplier, state *session.State, cfg *config.Config) Model {
	input := textinput.New()
	input.Placeholder = "输入消息，/ 唤出命令 · @ 引用文件 · $ 引用技能 · Ctrl+V 粘贴 · ! 执行 shell"
	input.PlaceholderStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	input.Prompt = "❯ "
	input.PromptStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("141"))
	input.Focus()
	input.CharLimit = 20000
	input.Width = 80

	vp := viewport.New(80, 10)

	return Model{
		ctx:              ctx,
		runner:           runner,
		manager:          manager,
		store:            store,
		applier:          applier,
		state:            state,
		cfg:              cfg,
		input:            input,
		viewport:         vp,
		status:           buildStatus(cfg.Agent.Name, state.Model, state.Workspace, state.Mode, true),
		events:           make(chan tea.Msg, 256),
		expandedTools:    make(map[int]bool),
		expandedThinking: make(map[int]bool),
		expandedProcess:  make(map[int]bool),
		toggleTargets:    make(map[int]toggleLine),
		subPanes:         make(map[string]*subAgentPane),
		subAgentByLine:   make(map[int]string),
		subMeta:          make(map[string]subMeta),
		subLinkLen:       -1,
		turnChangeIdx:    make(map[string]int),
		mouseEnabled:     true,
	}
}

func buildStatus(agent, model, workspace, mode string, mouseEnabled bool) string {
	status := fmt.Sprintf("agent=%s model=%s mode=%s | %s", agent, model, mode, workspace)
	if !mouseEnabled {
		status += " | mouse=off(/mouse)"
	}
	return status
}

// refreshStatus 重建纯文本状态串并设置活动状态徽章。m.status 的 key=value
// 纯文本格式是 slash 效果与测试的契约，不要往里拼彩色或状态后缀。
func (m *Model) refreshStatus(state string) {
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
	m.statusState = state
}

// --- slash.EffectContext implementation ---

func (m *Model) Mode() string      { return m.state.Mode }
func (m *Model) Model() string     { return m.state.Model }
func (m *Model) Workspace() string { return m.state.Workspace }

func (m *Model) SetMode(mode string) {
	parsed := safety.ParseMode(mode)
	m.state.Mode = string(parsed)
	if setter, ok := m.applier.(ModeSetter); ok {
		setter.SetMode(string(parsed))
	}
	_ = m.manager.UpdateMode(string(parsed))
}

func (m *Model) NewSession(mode, model, workspace string) error {
	_, err := m.manager.NewSession(mode, model, workspace)
	if err != nil {
		return err
	}
	m.state.Mode = m.manager.Current().Mode
	m.clearSubPanes()
	m.refreshStatus("")
	m.updateViewport()
	return nil
}

func (m *Model) ClearSession() error {
	_ = m.manager.ClearCurrent()
	m.state.Messages = nil
	m.clearSubPanes()
	m.updateViewport()
	return nil
}

func (m *Model) RenameSession(name string) error {
	return m.manager.RenameCurrent(name)
}

func (m *Model) ListSessions() ([]slash.SessionInfo, error) {
	sessions, err := m.manager.ListSessions()
	if err != nil {
		return nil, err
	}
	result := make([]slash.SessionInfo, len(sessions))
	for i, s := range sessions {
		result[i] = slash.SessionInfo{
			ID:        s.ID,
			Name:      s.Name,
			Mode:      s.Mode,
			Model:     s.Model,
			UpdatedAt: s.UpdatedAt.Format("2006-01-02 15:04"),
		}
	}
	return result, nil
}

func (m *Model) SwitchSession(id string) error {
	_, err := m.manager.SwitchSession(id)
	if err != nil {
		return err
	}
	m.state.Messages = session.LinesToMessages(m.manager.CurrentLines())
	m.state.Mode = m.manager.Current().Mode
	m.clearSubPanes()
	m.refreshStatus("")
	m.updateViewport()
	return nil
}

func (m *Model) OpenOverlay(name string) {
	switch name {
	case "session":
		m.openOverlay(overlaySession)
		m.sessionIndex = m.defaultSessionIndex()
	case "mode":
		m.openOverlay(overlayMode)
		m.modeIndex = 0
	case "model":
		m.openOverlay(overlayModel)
		m.modelIndex = 0
	case "provider":
		m.openOverlay(overlayProvider)
		m.configStep = 1
		m.configProvider = ""
		m.providerIndex = 0
		m.input.Placeholder = ""
	case "agent":
		m.openOverlay(overlayAgent)
		m.agentIndex = 0
	}
}

// SetAgent activates the named agent persona and persists the choice.
func (m *Model) SetAgent(name string) error {
	if !m.cfg.SetAgent(name) {
		return fmt.Errorf("unknown agent: %s", name)
	}
	if err := m.cfg.SaveConfigToDisk(); err != nil {
		return fmt.Errorf("save agent: %w", err)
	}
	m.refreshStatus("")
	return nil
}

func (m *Model) CloseOverlay()         { m.closeOverlay() }
func (m *Model) CloseSlashCompletion() { m.closeSlashCompletion() }

func (m *Model) SetInput(value string) {
	m.input.SetValue(value)
}

func (m *Model) AppendLine(line slash.LineInfo) {
	_ = m.manager.AppendLine(session.Line{
		Type:       line.Type,
		Content:    line.Content,
		ToolName:   line.ToolName,
		ToolInput:  line.ToolInput,
		ToolOutput: line.ToolOutput,
		Failed:     line.Failed,
	})
	m.updateViewport()
}

func (m *Model) RefreshView() { m.updateViewport() }
func (m *Model) UpdateStatus() {
	m.refreshStatus("")
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		textinput.Blink,
		m.loadSessionsCmd(),
	)
}

func (m Model) loadSessionsCmd() tea.Cmd {
	return func() tea.Msg {
		sessions, _ := m.manager.ListSessions()
		return sessionsLoadedMsg{sessions: sessions}
	}
}

func (m Model) startRenderTick() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(t time.Time) tea.Msg {
		return renderTickMsg(t)
	})
}

// --- mode update helper (shared by ShiftTab, /mode <name>, overlay Enter) ---

func (m *Model) updateMode(newMode string) {
	parsed := safety.ParseMode(newMode)
	m.state.Mode = string(parsed)
	if setter, ok := m.applier.(ModeSetter); ok {
		setter.SetMode(string(parsed))
	}
	_ = m.manager.UpdateMode(string(parsed))
	m.refreshStatus("")
}

// --- line rendering ---

func (m *Model) appendLine(line session.Line) {
	_ = m.manager.AppendLine(line)
	m.updateViewport()
}

func (m *Model) updateViewport() {
	content := m.renderLines()
	m.lastViewport = content
	m.viewport.SetContent(content)
	m.viewport.GotoBottom()
}

// updateViewportStreaming repaints during agent streaming. Unlike
// updateViewport it keeps the user's scroll position: repainting every tick
// with GotoBottom would otherwise yank the viewport down ~7x/second, making
// history unreadable while the agent works.
func (m *Model) updateViewportStreaming() {
	content := m.renderLines()
	if content == m.lastViewport {
		return
	}
	m.lastViewport = content
	atBottom := m.viewport.AtBottom()
	m.viewport.SetContent(content)
	if atBottom {
		m.viewport.GotoBottom()
	}
}

// --- streaming & turn-change state helpers ---

// resetStreaming clears the in-flight streaming buffers and typewriter state.
func (m *Model) resetStreaming() {
	m.currentResponse = ""
	m.thinkingContent = ""
	m.typewriterPos = 0
	m.thinkingTypewriterPos = 0
	delete(m.expandedThinking, -1)
	m.thinkingStart = time.Time{}
	m.thinkingElapsed = 0
}

// thinkingDuration reports how long the current thinking phase ran. While
// thinking is still streaming it returns the live elapsed time (the header
// ticks along); after answer text starts it returns the frozen duration.
func (m *Model) thinkingDuration() time.Duration {
	if m.thinkingElapsed > 0 {
		return m.thinkingElapsed
	}
	if !m.thinkingStart.IsZero() {
		return time.Since(m.thinkingStart)
	}
	return 0
}

// flushStreamingLine folds whatever streamed so far into a completed assistant
// history line, so the next block (a tool card, a new turn) starts below text
// that already arrived. The thinking phase's duration rides along in
// line.Duration so the "思考 · 持续了 N 秒" header survives reloads.
func (m *Model) flushStreamingLine() {
	if m.currentResponse == "" && m.thinkingContent == "" {
		return
	}
	line := session.Line{Type: "assistant", Content: m.currentResponse, Thinking: m.thinkingContent}
	if m.thinkingContent != "" {
		line.Duration = m.thinkingDuration().String()
	}
	// Clear the streaming buffers BEFORE the append repaints: appendLine
	// renders the finished history line, and the still-filled streaming block
	// would paint the same turn a second time — a frame that then lingers as
	// the last one painted, because the render tick stops once the run ends.
	m.resetStreaming()
	m.appendLine(line)
}

// recordChange folds a workspace mutation into the per-turn tracker, keeping
// one entry per path: a later edit doesn't outweigh an earlier creation.
func (m *Model) recordChange(e changeEntry) {
	key := e.Path
	if e.Action == changeMoved {
		key = e.Dst
	}
	if i, ok := m.turnChangeIdx[key]; ok {
		if m.turnChanges[i].Action == changeCreated && e.Action == changeUpdated {
			return
		}
		m.turnChanges[i] = e
		return
	}
	m.turnChanges = append(m.turnChanges, e)
	m.turnChangeIdx[key] = len(m.turnChanges) - 1
}

// flushTurnChanges appends the workspace-change summary collected during the
// finished run and resets the tracker.
func (m *Model) flushTurnChanges() {
	if len(m.turnChanges) == 0 {
		return
	}
	m.appendLine(session.Line{Type: "changes", Content: changesToJSON(m.turnChanges)})
	m.resetTurnChanges()
}

func (m *Model) resetTurnChanges() {
	m.turnChanges = nil
	m.turnChangeIdx = make(map[string]int)
}

// --- floating panes & layout ---

// applyLayout sizes the main viewport for the current terminal size, then
// repaints it and any open floating pane. Floating panes hover above the
// conversation, so the viewport width never depends on pane state — opening
// or closing one must not reflow or rescroll the chat.
func (m *Model) applyLayout() {
	if m.width <= 0 {
		return
	}
	prevYOffset := m.viewport.YOffset
	wasAtBottom := m.viewport.AtBottom()
	vpW := m.width - 4
	vpH := max(5, m.height-statusBarHeight-inputBoxHeight)
	m.viewport = viewport.New(max(20, vpW), vpH)
	m.md.Reset() // width changed: invalidate markdown cache
	content := m.renderLines()
	m.lastViewport = content
	m.viewport.SetContent(content)
	if wasAtBottom || prevYOffset == 0 {
		m.viewport.GotoBottom()
	} else {
		m.viewport.SetYOffset(prevYOffset)
	}
	m.layoutPanes()
}

func (m *Model) activePane() *subAgentPane {
	if m.activeSub == "" {
		return nil
	}
	return m.subPanes[m.activeSub]
}

// toggleSubPane opens/closes the replay pane for a sub-agent run. Clicking a
// different sub_agent line switches panes. A pane the start event hasn't
// created yet (running card clicked at dispatch time) gets a placeholder that
// the incoming events then fill; a pane whose run only exists in persisted
// history (session reload) is rebuilt from the session lines instead.
func (m *Model) toggleSubPane(id string) {
	pane := m.subPanes[id]
	if pane == nil {
		pane = newSubAgentPane(id, "")
		m.subPanes[id] = pane
		m.seedSubPaneFromHistory(pane, id)
	}
	if m.activeSub == id {
		m.activeSub = ""
		return
	}
	m.activeSub = id
	m.fileView = nil // floating panes are mutually exclusive
	m.ensureSubPaneLayout(pane)
}

// subMeta is the display identity of one delegated run: the task text and the
// subagent_type it was dispatched with.
type subMeta struct {
	task      string
	agentType string
}

// subLineID derives the sub-agent id a tool line belongs to: the persisted
// SubAgentID, else the id quoted in a background dispatch output ("sub-agent
// <id> dispatched …", older sessions), else a synthetic history id so the
// line still opens a result modal after reload.
func subLineID(l session.Line, idx int) string {
	if l.SubAgentID != "" {
		return l.SubAgentID
	}
	if rest, ok := strings.CutPrefix(l.ToolOutput, "sub-agent "); ok {
		if id, tail, found := strings.Cut(rest, " "); found && strings.HasPrefix(tail, "dispatched") {
			return id
		}
	}
	return fmt.Sprintf("hist:%d", idx)
}

// taskIDFromInput parses task_id from a task_output call's JSON input.
func taskIDFromInput(input string) string {
	var raw map[string]interface{}
	if err := json.Unmarshal([]byte(input), &raw); err != nil {
		return ""
	}
	id, _ := raw["task_id"].(string)
	return strings.TrimSpace(id)
}

// subAgentTaskMeta parses task and subagent_type from a sub_agent input JSON.
func subAgentTaskMeta(input string) (task, agentType string) {
	var raw map[string]interface{}
	if err := json.Unmarshal([]byte(input), &raw); err != nil {
		return "", ""
	}
	task, _ = raw["task"].(string)
	agentType, _ = raw["subagent_type"].(string)
	return task, agentType
}

// taskReportFromOutput strips the task_output wrapper ("task <id> completed:")
// so the seeded pane shows the bare report; other shapes pass through whole.
func taskReportFromOutput(id, out string) string {
	if report, ok := strings.CutPrefix(out, "task "+id+" completed:\n"); ok {
		return report
	}
	return out
}

// relinkSubLines rebuilds the session line -> sub-agent id links from the
// persisted lines (sub_agent dispatches plus the task_output calls that
// collected their reports), so history reloads and session switches keep the
// cards clickable as the same agent. Runs only when the line count changed.
func (m *Model) relinkSubLines() {
	lines := m.manager.CurrentLines()
	if len(lines) == m.subLinkLen {
		return
	}
	m.subLinkLen = len(lines)
	m.subAgentByLine = make(map[int]string, len(m.subAgentByLine))
	for i, l := range lines {
		if l.Type != "tool" {
			continue
		}
		switch l.ToolName {
		case "sub_agent":
			id := subLineID(l, i)
			m.subAgentByLine[i] = id
			if task, agentType := subAgentTaskMeta(l.ToolInput); task != "" {
				m.subMeta[id] = subMeta{task: task, agentType: agentType}
			}
		case "task_output":
			if id := taskIDFromInput(l.ToolInput); id != "" {
				m.subAgentByLine[i] = id
			}
		}
	}
}

// seedSubPaneFromHistory rebuilds a replay pane that has no live state (the
// session was reloaded): the persisted sub_trace on the dispatch line restores
// every node the live replay showed (task, thinking, tool calls, report);
// sessions saved before that field exist fall back to task + report rebuilt
// from the dispatch and task_output lines.
func (m *Model) seedSubPaneFromHistory(pane *subAgentPane, id string) {
	var task, agentType, dispatchOut, report string
	var trace []session.Line
	for i, l := range m.manager.CurrentLines() {
		if l.Type != "tool" {
			continue
		}
		switch l.ToolName {
		case "sub_agent":
			if subLineID(l, i) != id {
				continue
			}
			task, agentType = subAgentTaskMeta(l.ToolInput)
			dispatchOut = l.ToolOutput
			trace = l.SubTrace
		case "task_output":
			if taskIDFromInput(l.ToolInput) != id {
				continue
			}
			report = taskReportFromOutput(id, l.ToolOutput)
		}
	}
	if task == "" && report == "" && dispatchOut == "" {
		return // nothing persisted for this id; keep the empty placeholder
	}
	if task == "" {
		task = id
	}
	pane.task = task
	pane.agentType = agentType
	// Full trail persisted: replay it verbatim so the modal shows the same
	// nodes (thinking, tool calls) the live pane did.
	if len(trace) > 0 {
		pane.lines = append(pane.lines, trace...)
		for _, l := range trace {
			if l.Type == "error" {
				pane.failed = true
			}
		}
		return
	}
	if report == "" {
		report = dispatchOut // a synchronous run's output is the report itself
	}
	if report != "" {
		pane.lines = append(pane.lines,
			session.Line{Type: "user", Content: task},
			session.Line{Type: "assistant", Content: report})
	} else {
		pane.lines = append(pane.lines, session.Line{Type: "user", Content: task})
	}
}

// subPaneBadges snapshots the live state of all sub-agent panes for rendering.
// pendingPanes is ordered by start time so multiple live cards render stably
// across repaints (map iteration order would make them flicker).
func (m *Model) subPaneBadges() (map[string]subPaneBadge, []string) {
	linked := make(map[string]bool, len(m.subAgentByLine))
	for _, id := range m.subAgentByLine {
		linked[id] = true
	}
	badges := make(map[string]subPaneBadge, len(m.subPanes))
	type pendingPane struct {
		id      string
		started time.Time
	}
	var pending []pendingPane
	for id, pane := range m.subPanes {
		badge := subPaneBadge{id: id, task: pane.task, agentType: pane.agentType, running: pane.running, failed: pane.failed}
		if pane.running && !pane.started.IsZero() {
			badge.elapsed = time.Since(pane.started)
		}
		badges[id] = badge
		// Synthesize a live card only while the run has no tool line yet AND
		// is still going; finished runs always have (or will get) their line.
		if pane.running && !linked[id] {
			pending = append(pending, pendingPane{id: id, started: pane.started})
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if !pending[i].started.Equal(pending[j].started) {
			return pending[i].started.Before(pending[j].started)
		}
		return pending[i].id < pending[j].id
	})
	ids := make([]string, len(pending))
	for i, p := range pending {
		ids[i] = p.id
	}
	return badges, ids
}

// anySubRunning reports whether any sub-agent pane is still streaming, so the
// render tick keeps advancing live panes after the main turn has ended.
func (m *Model) anySubRunning() bool {
	for _, pane := range m.subPanes {
		if pane.running {
			return true
		}
	}
	return false
}

// applySubAgentEvent folds a streamed sub-agent progress event into its pane.
func (m *Model) applySubAgentEvent(ev subAgentEvent) {
	pane := m.subPanes[ev.ID]
	if pane == nil {
		pane = newSubAgentPane(ev.ID, ev.Task)
		m.subPanes[ev.ID] = pane
	}
	if pane.task == "" && ev.Task != "" {
		pane.task = ev.Task // placeholder created by an early click
	}
	width, _ := m.subOverlayVpSize()
	pane.applyEvent(width, ev)
	// A finished background run announces itself in the conversation: the
	// dispatching turn may be long over, and the model only sees the report
	// once it calls task_output.
	if ev.Kind == "done" || ev.Kind == "error" {
		// The pane is finalized: persist the full node trail onto the dispatch
		// line so a reloaded session replays every step, not just the report.
		m.persistSubTrace(pane)
		if pane.bg {
			note := "后台子任务 " + ev.ID + " 已完成 — 用 task_output（task_id: \"" + ev.ID + "\"）获取报告"
			if ev.Kind == "error" {
				note = "后台子任务 " + ev.ID + " 失败：" + ev.Text
			}
			m.appendLine(session.Line{Type: "system", Content: note})
			return
		}
		m.updateViewportStreaming()
		return
	}
	if ev.Kind == "start" {
		// A live running card just materialized (or the task line flipped to
		// 运行中); later chunk events only touch the pane, whose repaint is
		// driven by renderTick.
		m.updateViewportStreaming()
	}
	// Newly opened pane may not have a viewport yet (if it was never shown
	// the pane is rendered lazily on open via ensureSubPaneLayout).
}

// persistSubTrace snapshots a finished sub-agent pane's full node trail (task,
// thinking, tool calls, report) onto its sub_agent dispatch line. Background
// runs finishing after their turn rely on this to update the already-persisted
// line; failures only cost the post-reload replay, never the live session.
func (m *Model) persistSubTrace(pane *subAgentPane) {
	if pane == nil || len(pane.lines) == 0 {
		return
	}
	for i, l := range m.manager.CurrentLines() {
		if l.Type != "tool" || l.ToolName != "sub_agent" || subLineID(l, i) != pane.id {
			continue
		}
		trace := append([]session.Line(nil), pane.lines...)
		if err := m.manager.SetSubTrace(i, trace); err != nil {
			// 轨迹持久化失败只影响重载后的回放，不打断会话。
			m.appendLine(session.Line{Type: "system", Content: "子任务轨迹保存失败: " + err.Error()})
		}
		return
	}
}

// collapseActiveProcess clears any explicit process-fold override for the
// newest turn so that, once execution stops, the fold returns to its collapsed
// default even if the user toggled it while the turn was running.
func (m *Model) collapseActiveProcess() {
	if gid, ok := lastTurnStart(m.manager.CurrentLines()); ok {
		delete(m.expandedProcess, gid)
	}
}

// finishSubPanes stops panes whose run cannot report its own end after a main
// run finishes: synchronous runs finalize via their done event before the tool
// message, so only a lost event needs this net. Background runs outlive the
// turn and keep streaming until their own done/error event arrives.
func (m *Model) finishSubPanes() {
	width, _ := m.subOverlayVpSize()
	for _, pane := range m.subPanes {
		if pane.running && !pane.bg {
			pane.finalize()
			pane.running = false
			pane.repaint(width, false)
		}
	}
}

// clearSubPanes drops all pane state (session switch/new/clear).
func (m *Model) clearSubPanes() {
	m.subPanes = make(map[string]*subAgentPane)
	m.subAgentByLine = make(map[int]string)
	m.subMeta = make(map[string]subMeta)
	m.subLinkLen = -1 // 行关联随会话失效，下次渲染重建
	m.activeSub = ""
	m.fileView = nil
	m.expandedTools = make(map[int]bool)
	m.expandedThinking = make(map[int]bool)
	m.expandedProcess = make(map[int]bool)
	m.resetTurnChanges()
}

func (m *Model) renderLines() string {
	m.toggleTargets = make(map[int]toggleLine)
	m.relinkSubLines()
	badges, pending := m.subPaneBadges()
	// 空会话且无流式内容时，顶部先给一条品牌横幅（占位行参与行号计数，
	// 必须经 renderConversation 的 header 计入，否则点击目标整体错位）。
	header := ""
	if len(m.manager.CurrentLines()) == 0 && m.currentResponse == "" && m.thinkingContent == "" {
		header = startupPage(m)
	}
	content := renderConversation(convView{
		header:           header,
		lines:            m.manager.CurrentLines(),
		streamText:       m.currentResponse,
		streamThinking:   m.thinkingContent,
		textPos:          m.typewriterPos,
		thinkPos:         m.thinkingTypewriterPos,
		busy:             m.busy,
		expandedTools:    m.expandedTools,
		expandedThinking: m.expandedThinking,
		expandedProcess:  m.expandedProcess,
		thinkElapsed:     m.thinkingDuration(),
		frame:            m.tickCount,
		md:               &m.md,
		width:            m.viewport.Width,
		targets:          m.toggleTargets,
		subAgentLines:    m.subAgentByLine,
		subBadges:        badges,
		subMeta:          m.subMeta,
		pendingPanes:     pending,
	})
	return content
}

// --- generic list rendering ---

// renderSelectList 渲染浮层选择列表；样式与布局统一由 uikit.SelectList 提供。
func renderSelectList(header string, items []string, current string, selectedIndex int) string {
	return uikit.SelectList(header, items, current, selectedIndex)
}

// --- Update: main dispatch ---

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case renderTickMsg:
		// Single driver while busy: "thinking" dots, thinking typewriter and
		// answer typewriter all advance here. The tick reschedules itself for
		// as long as the agent is running — it must never kill its own chain
		// before the first stream chunk arrives, or nothing repaints until
		// the response completes. Background sub-agents keep the chain alive
		// after the turn ends so their live panes and cards keep ticking.
		if !m.busy && !m.anySubRunning() {
			return m, nil
		}
		m.tickCount++
		m.typewriterPos = uikit.Reveal(m.currentResponse, m.typewriterPos)
		m.thinkingTypewriterPos = uikit.Reveal(m.thinkingContent, m.thinkingTypewriterPos)
		m.updateViewportStreaming()
		// Sub-agent panes stream in parallel; advance their typewriters too.
		for _, pane := range m.subPanes {
			if pane.running {
				pane.advance()
				pane.repaint(max(20, pane.vp.Width), false)
			}
		}
		return m, m.startRenderTick()
	case sessionsLoadedMsg:
		wasEmpty := len(m.sessionList) == 0
		m.sessionList = msg.sessions
		if m.overlay == overlaySession {
			// 列表打开后加载才完成：若此前因空列表停在 "new"，跳到第一条历史
			if wasEmpty && len(msg.sessions) > 0 && m.sessionIndex == 0 {
				m.sessionIndex = 1
			}
			m.sessionIndex = min(m.sessionIndex, len(msg.sessions))
		}
		return m, nil
	case endpointModelsMsg:
		return m.handleEndpointModels(msg), nil
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.input.Width = max(20, msg.Width-4)
		m.applyLayout()
		return m, nil
	case tea.MouseMsg:
		return m.handleMouse(msg)
	case clipboardMsg:
		return m.handleClipboardPaste(msg)
	case tea.KeyMsg:
		// Overlay mode dispatch
		if m.overlay != overlayNone {
			return m.handleOverlayKeys(msg)
		}
		// Slash completion navigation
		if m.slashOpen && (msg.Type == tea.KeyUp || msg.Type == tea.KeyDown || msg.Type == tea.KeyTab) {
			return m.handleSlashKeys(msg)
		}
		return m.handleNormalKeys(msg)
	case outputMsg:
		content := string(msg)
		if strings.HasPrefix(content, "\x00subagent:") {
			raw := strings.TrimPrefix(content, "\x00subagent:")
			if ev, ok := parseSubAgentEvent(raw); ok {
				m.applySubAgentEvent(ev)
			}
			return m, nil
		}
		if strings.HasPrefix(content, "\x00thinking:") {
			chunk := strings.TrimPrefix(content, "\x00thinking:")
			// Start the thinking-phase clock at the segment's first chunk.
			if m.thinkingContent == "" {
				m.thinkingStart = time.Now()
			}
			m.thinkingContent += chunk
		} else {
			// Answer text started — freeze the thinking clock. The thinking
			// block stays expanded (zcode style): the reasoning remains visible
			// above the answer unless the user collapses it.
			if m.currentResponse == "" && m.thinkingContent != "" && m.thinkingElapsed == 0 {
				m.thinkingElapsed = time.Since(m.thinkingStart)
			}
			m.currentResponse += content
		}
		return m, nil
	case toolMsg:
		// Finalize any pending streaming text before appending the tool line,
		// so the text appears above the tool call in correct order.
		m.flushStreamingLine()
		// A synchronous sub_agent run has already streamed its done event by
		// the time the tool line lands (onTool fires after execution), so the
		// pane holds the full node trail — persist it onto the dispatch line
		// for post-reload replay.
		var subTrace []session.Line
		if msg.call.SubAgentID != "" && !msg.call.SubAgentAsync {
			if pane := m.subPanes[msg.call.SubAgentID]; pane != nil {
				pane.finalize()
				pane.running = false
				subTrace = append([]session.Line(nil), pane.lines...)
				pane.repaint(max(20, pane.vp.Width), false)
			}
		}
		m.appendLine(session.Line{
			Type:       "tool",
			ToolName:   msg.call.Name,
			ToolInput:  msg.call.Input,
			Duration:   msg.call.Duration.String(),
			ToolOutput: msg.call.Output,
			Failed:     !msg.call.Succeeded,
			SubAgentID: msg.call.SubAgentID,
			SubTrace:   subTrace,
		})
		m.expandedTools[len(m.manager.CurrentLines())-1] = false
		if msg.call.Name == "todo_write" {
			m.refreshStatus("") // the status bar shows a live todo badge
		}
		if msg.call.SubAgentID != "" {
			lineIdx := len(m.manager.CurrentLines()) - 1
			m.subAgentByLine[lineIdx] = msg.call.SubAgentID
			m.updateViewportStreaming()
		}
		if pending := msg.call.Pending; pending != nil {
			if pending.IsNew || m.state.Mode == "bypass" {
				if err := m.applier.ApplyWrite(pending.Path, pending.Content); err != nil {
					m.appendLine(session.Line{Type: "error", Content: err.Error()})
				} else {
					m.appendLine(session.Line{Type: "system", Content: "已写入 " + pending.Path})
					m.recordChange(appliedWriteChange(pending))
				}
			} else {
				m.pending = pending
				m.pendingIndex = 0
				m.appendLine(session.Line{Type: "pending", Content: pending.Diff})
				m.openOverlay(overlayPending)
			}
		} else if change, ok := workspaceChangeFromCall(msg.call); ok {
			m.recordChange(change)
		}
		return m, nil
	case errMsg:
		m.busy = false
		m.cancel = nil
		m.finishSubPanes()
		m.collapseActiveProcess()
		m.resetStreaming()
		// Writes that already landed still count, even on a failed run.
		m.flushTurnChanges()
		if m.interrupted {
			// User-initiated interrupt already reported; don't stack a
			// "context canceled" error line on top of it.
			m.announceQueued()
			m.updateViewport()
			return m, nil
		}
		m.appendLine(session.Line{Type: "error", Content: msg.err.Error()})
		m.refreshStatus("error")
		m.announceQueued()
		return m, nil
	case doneMsg:
		m.busy = false
		m.cancel = nil
		m.finishSubPanes()
		m.collapseActiveProcess()
		m.flushStreamingLine()
		m.flushTurnChanges()
		m.refreshStatus("")
		// Repaint even when the turn produced neither a final text line nor
		// workspace changes, so the process fold visually collapses on finish.
		m.updateViewport()
		// A queued submission starts the next turn right away.
		if len(m.queue) > 0 {
			next := m.queue[0]
			m.queue = m.queue[1:]
			return m.startAgent(next)
		}
		return m, nil
	case compactMsg:
		m.busy = false
		m.cancel = nil
		m.refreshStatus("")
		if m.interrupted {
			// Esc already reported the interrupt; nothing else to show.
			m.interrupted = false
			return m, nil
		}
		if msg.err != nil {
			m.appendLine(session.Line{Type: "error", Content: "compact failed: " + msg.err.Error()})
			m.status += " error"
			return m, nil
		}
		m.appendLine(session.Line{Type: "compact", Content: msg.summary})
		m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("compacted %d messages into a summary", msg.from)})
		m.updateViewport()
		return m, nil
	case memoryEditedMsg:
		if msg.err != nil {
			m.appendLine(session.Line{Type: "error", Content: "editor exited with: " + msg.err.Error()})
		} else {
			m.appendLine(session.Line{Type: "system", Content: "AGENTS.md saved — instructions apply from the next agent round"})
		}
		m.updateViewport()
		return m, nil
	case copyErrMsg:
		m.appendLine(session.Line{Type: "error", Content: "复制失败: " + string(msg)})
		return m, nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

// --- slash command result dispatch ---

func (m Model) handleSlashResult(value string, result slash.Result) (tea.Model, tea.Cmd) {
	// Execute effect if command returned one
	if result.Effect != nil {
		effectResult := result.Effect(&m)
		// Merge outputs
		if effectResult.Output != "" {
			result.Output = effectResult.Output
		}
		if effectResult.Exit {
			result.Exit = true
		}
		if effectResult.Data != "" {
			result.Data = effectResult.Data
		}
	}

	// Action dispatch for overlay commands
	switch result.Action {
	case slash.ActionShowSessions:
		m.openOverlay(overlaySession)
		m.sessionIndex = m.defaultSessionIndex()
		return m, m.loadSessionsCmd()
	case slash.ActionShowModes:
		m.openOverlay(overlayMode)
		m.modeIndex = 0
		return m, nil
	case slash.ActionShowModelList:
		m.openOverlay(overlayModel)
		m.modelIndex = 0
		return m, nil
	case slash.ActionShowEndpointModels:
		m.openOverlay(overlayEndpointModels)
		m.endpointModels = nil
		m.endpointErr = ""
		m.endpointLoading = true
		m.endpointIndex = 0
		return m, m.fetchEndpointModelsCmd(false)
	case slash.ActionSaveEndpointModels:
		m.closeSlashCompletion()
		m.input.SetValue("")
		m.appendLine(session.Line{Type: "slash", Content: value})
		m.appendLine(session.Line{Type: "system", Content: "正在从端点拉取模型列表…"})
		return m, m.fetchEndpointModelsCmd(true)
	case slash.ActionShowProviders:
		m.openOverlay(overlayProvider)
		m.configStep = 1
		m.configProvider = ""
		m.providerIndex = 0
		m.input.Placeholder = ""
		return m, nil
	case slash.ActionShowAgents:
		m.openOverlay(overlayAgent)
		m.agentIndex = 0
		return m, nil
	case slash.ActionToggleMouse:
		cmd := m.toggleMouse()
		m.closeSlashCompletion()
		m.input.SetValue("")
		return m, cmd
	case slash.ActionShowTodos:
		m.closeSlashCompletion()
		m.input.SetValue("")
		m.overlay = overlayTodo
		return m, nil
	case slash.ActionExportSession:
		m.closeSlashCompletion()
		m.input.SetValue("")
		out := m.exportSession(result.Data)
		m.appendLine(session.Line{Type: "slash", Content: value})
		m.appendLine(session.Line{Type: "system", Content: out})
		return m, nil
	case slash.ActionCopyLastReply:
		m.closeSlashCompletion()
		m.input.SetValue("")
		return m.handleCopyLastReply(value)
	case slash.ActionSubmitPrompt:
		// /init: show the command line, then run the generated prompt through
		// the agent like a normal user turn.
		m.appendLine(session.Line{Type: "slash", Content: value})
		if result.Output != "" {
			m.appendLine(session.Line{Type: "slash", Content: result.Output})
		}
		return m.startAgent(result.Data)
	case slash.ActionCompact:
		return m.startCompact(value, result)
	case slash.ActionEditMemory:
		m.closeSlashCompletion()
		m.input.SetValue("")
		editor := strings.Fields(os.Getenv("VISUAL"))
		if len(editor) == 0 {
			editor = strings.Fields(os.Getenv("EDITOR"))
		}
		if len(editor) == 0 {
			editor = []string{"vi"}
		}
		cmd := exec.Command(editor[0], append(editor[1:], result.Data)...)
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return memoryEditedMsg{err: err} })
	}

	// Fallback: append slash output line
	m.appendLine(session.Line{Type: "slash", Content: value})
	if result.Output != "" {
		m.appendLine(session.Line{Type: "slash", Content: result.Output})
	}
	m.closeSlashCompletion()
	m.input.SetValue("")
	if result.Exit {
		return m, tea.Quit
	}
	return m, nil
}

// --- agent launch ---

func (m Model) startAgent(value string, atts ...pendingAttachment) (tea.Model, tea.Cmd) {
	m.attachments = nil
	var pastedBlocks []string
	var images []session.ImageAttachment
	for _, att := range atts {
		switch att.kind {
		case "text":
			pastedBlocks = append(pastedBlocks, fmt.Sprintf("[Pasted text #%d +%d lines]\n%s\n[/Pasted text #%d]", att.id, att.lines, att.text, att.id))
		case "image":
			images = append(images, session.ImageAttachment{Name: att.name, MediaType: att.mediaType, Path: att.path})
		}
	}
	pastedText := strings.Join(pastedBlocks, "\n\n")
	lineContent := value
	if pastedText != "" {
		if lineContent != "" {
			lineContent += "\n\n"
		}
		lineContent += pastedText
	}
	m.appendLine(session.Line{Type: "user", Content: lineContent, Images: images})
	m.rememberInput(value)
	// Auto-name session with first user message
	if m.manager.Current().Name == "" {
		nameSrc := value
		if nameSrc == "" {
			nameSrc = "附件消息"
		}
		truncated := nameSrc
		if len(truncated) > 40 {
			truncated = truncated[:40] + "..."
		}
		_ = m.manager.RenameCurrent(truncated)
		_ = m.manager.PersistCurrent()
	}
	m.resetStreaming()
	m.resetTurnChanges()
	m.tickCount = 0
	m.closeSlashCompletion()
	m.input.SetValue("")
	if m.cfg.APIKey() == "" {
		m.appendLine(session.Line{Type: "error", Content: "api_key not configured - set it in ~/.tinycode/keys.json or env TC_API_KEY"})
		return m, nil
	}
	m.busy = true
	m.interrupted = false
	m.state.Interrupted = false
	m.refreshStatus("running")
	runCtx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	go func(input string, att agent.Attachments, lineText string) {
		onTool := func(call agent.ToolCall) { m.events <- toolMsg{call: call} }
		onChunk := func(chunk string) error {
			m.events <- outputMsg(chunk)
			return nil
		}
		var err error
		if ar, ok := m.runner.(attachmentRunner); ok && (att.PastedText != "" || len(att.Images) > 0) {
			err = ar.RunWithAttachments(runCtx, m.state, input, att, onTool, onChunk)
		} else {
			err = m.runner.Run(runCtx, m.state, lineText, onTool, onChunk)
		}
		if err != nil {
			m.events <- errMsg{err: err}
			return
		}
		m.events <- doneMsg{}
	}(value, agent.Attachments{PastedText: pastedText, Images: images}, lineContent)
	return m, m.startRenderTick()
}

// startCompact summarizes and truncates the conversation (/compact). It runs
// like an agent turn: busy status, cancellable with Esc, result appended when
// the summary comes back.
func (m Model) startCompact(value string, result slash.Result) (tea.Model, tea.Cmd) {
	m.appendLine(session.Line{Type: "slash", Content: value})
	if result.Output != "" {
		m.appendLine(session.Line{Type: "slash", Content: result.Output})
	}
	m.closeSlashCompletion()
	m.input.SetValue("")
	if m.cfg.APIKey() == "" {
		m.appendLine(session.Line{Type: "error", Content: "api_key not configured - set it in ~/.tinycode/keys.json or env TC_API_KEY"})
		return m, nil
	}
	if len(m.state.Messages) == 0 {
		m.appendLine(session.Line{Type: "system", Content: "nothing to compact: the conversation is empty"})
		return m, nil
	}
	from := len(m.state.Messages)
	m.busy = true
	m.interrupted = false
	m.refreshStatus("compacting")
	runCtx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	go func() {
		summary, err := m.runner.Compact(runCtx, m.state)
		m.events <- compactMsg{summary: summary, from: from, err: err}
	}()
	return m, m.startRenderTick()
}

// --- slash completion ---

func (m Model) handleSlashKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyTab:
		m.applyCurrentSuggestion()
		return m, nil
	case tea.KeyUp:
		if m.slashIndex > 0 {
			m.slashIndex--
			m.slashRender = buildSlashRender(m.slashSuggestions, m.slashIndex)
		}
		return m, nil
	case tea.KeyDown:
		if m.slashIndex < len(m.slashSuggestions)-1 {
			m.slashIndex++
			m.slashRender = buildSlashRender(m.slashSuggestions, m.slashIndex)
		}
		return m, nil
	}
	return m, nil
}

// --- completion popup helpers live in complete.go (slash + @file mentions) ---

// --- View rendering ---

func (m Model) View() string {
	statusBar := m.renderStatusBar()

	inputView := m.inputStyle().Render(m.renderInputView())

	// Overlay mode — render overlay content + input
	if m.overlay != overlayNone {
		// Pending overlay shows diff + choices above input, keeping history visible
		if m.overlay == overlayPending {
			bodyStyle := lipgloss.NewStyle().
				Border(lipgloss.NormalBorder(), false, true, false, true).
				BorderForeground(lipgloss.Color("62"))
			body := bodyStyle.Render(m.viewport.View())
			// Pending write: dedicated file-update card (path + stats + colored diff)
			diffView := ""
			if m.pending != nil && m.pending.Diff != "" {
				diffView = fileCard{Path: m.pending.Path, Diff: m.pending.Diff, Expanded: true, Width: max(40, m.width-4)}.View()
			}
			pendingChoices := renderSelectList("Pending write (↑↓ select, Enter confirm, Esc cancel):", pendingOptions, "", m.pendingIndex)
			inputView = lipgloss.JoinVertical(lipgloss.Left, diffView, pendingChoices, inputView)
			return lipgloss.JoinVertical(lipgloss.Left,
				statusBar,
				body,
				inputView,
			)
		}
		return lipgloss.JoinVertical(lipgloss.Left,
			statusBar,
			m.renderOverlay(),
			inputView,
		)
	}

	// Normal mode — messages + input + optional slash completion
	bodyStyle := lipgloss.NewStyle().
		Border(lipgloss.NormalBorder(), false, true, false, true).
		BorderForeground(lipgloss.Color("62"))
	body := bodyStyle.Render(m.viewport.View())
	// Floating panes hover over the conversation: the file viewer docks to
	// the right, the sub-agent replay floats centered over the chat.
	if block, w := m.renderFileViewPane(); block != "" {
		body = overlayRight(body, block, m.width, w)
	} else if block := m.renderSubOverlay(); block != "" {
		body = overlayCentered(body, block, m.width, m.subOverlayWidth(), m.subOverlayX(), subOverlayVMargin)
	}

	completion := m.renderSlashCompletion()
	if completion != "" {
		inputView = lipgloss.JoinVertical(lipgloss.Left, inputView, completion)
	}

	return lipgloss.JoinVertical(lipgloss.Left,
		statusBar,
		body,
		inputView,
	)
}

// exportSession writes the current conversation to a Markdown file and
// reports the outcome for the conversation log.
func (m *Model) exportSession(target string) string {
	content := session.ExportMarkdown(m.manager.CurrentLines())
	if dir := filepath.Dir(target); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "export failed: " + err.Error()
		}
	}
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		return "export failed: " + err.Error()
	}
	return "已导出会话到 " + target
}

// copyCommand detects the platform clipboard helper for /copy.
func copyCommand() (string, []string) {
	candidates := [][]string{
		{"pbcopy"},
		{"wl-copy"},
		{"xclip", "-selection", "clipboard"},
		{"xsel", "--clipboard", "--input"},
		{"clip.exe"},
	}
	for _, c := range candidates {
		if path, err := exec.LookPath(c[0]); err == nil && path != "" {
			return c[0], c
		}
	}
	return "", nil
}

// handleCopyLastReply pipes the latest assistant reply into the system
// clipboard; it reports the outcome as a system line.
func (m Model) handleCopyLastReply(value string) (tea.Model, tea.Cmd) {
	m.appendLine(session.Line{Type: "slash", Content: value})
	last := ""
	lines := m.manager.CurrentLines()
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].Type == "assistant" && strings.TrimSpace(lines[i].Content) != "" {
			last = lines[i].Content
			break
		}
	}
	if strings.TrimSpace(last) == "" {
		m.appendLine(session.Line{Type: "system", Content: "没有可复制的助手回复"})
		return m, nil
	}
	name, argv := copyCommand()
	if name == "" {
		m.appendLine(session.Line{Type: "system", Content: "未找到剪贴板工具（pbcopy/wl-copy/xclip/xsel/clip.exe）"})
		return m, nil
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin = strings.NewReader(last)
	m.appendLine(session.Line{Type: "system", Content: "已复制最后一条助手回复到剪贴板"})
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
		if err != nil {
			return copyErrMsg(err.Error())
		}
		return nil
	})
}

func (m Model) renderSlashCompletion() string {
	return m.slashRender
}

func buildSlashRender(suggestions []slash.Suggestion, selectedIndex int) string {
	if len(suggestions) == 0 {
		return ""
	}
	selectedIndex = max(0, min(selectedIndex, len(suggestions)-1))
	// 滚动窗口：始终让选中项落在可见的 maxSuggestions 行内；光标越过底部后
	// 窗口跟着下移，菜单随下箭头滚动而不是让光标跑出屏幕。
	start := max(0, selectedIndex-maxSuggestions+1)
	end := min(len(suggestions), start+maxSuggestions)
	items := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		suggestion := suggestions[i]
		line := suggestion.Display
		if suggestion.Description != "" {
			line += " — " + suggestion.Description
		}
		if i == selectedIndex {
			items = append(items, styleSelected.Render("> "+line))
			continue
		}
		items = append(items, styleItem.Render("  "+line))
	}
	return lipgloss.NewStyle().PaddingLeft(1).Render(strings.Join(items, "\n"))
}

// inputStyle 输入框边框跟随模式主色：Shift+Tab 切换权限模式时边框即时变色。
func (m Model) inputStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(modeColor(m.state.Mode)).
		Padding(0, 1)
}

// --- utilities ---

// --- tool display helpers live in card.go; workspace-change tracking in changes.go ---

func isTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

// --- entry points ---

func Run(ctx context.Context, runner Runner, manager SessionManager, store SessionStore, applier FileApplier, state *session.State, cfg *config.Config, todos *tools.TodoStore) error {
	if !isTerminal() {
		return RunLineMode(ctx, runner, manager, store, applier, state, cfg, os.Stdin, os.Stdout)
	}
	// Start with a new session on every launch
	_, _ = manager.NewSession(state.Mode, state.Model, state.Workspace)
	model := NewModel(ctx, runner, manager, store, applier, state, cfg)
	model.todos = todos
	options := []tea.ProgramOption{tea.WithInput(os.Stdin), tea.WithOutput(os.Stdout), tea.WithAltScreen(), tea.WithMouseCellMotion()}
	program := tea.NewProgram(model, options...)

	// Start event pump goroutine: reads from m.events and delivers messages
	// to Bubbletea via program.Send(). This replaces the old waitForEvent()
	// pattern which created duplicate goroutines that caused streaming
	// character ordering issues.
	pumpCtx, pumpCancel := context.WithCancel(ctx)
	go func() {
		for {
			select {
			case <-pumpCtx.Done():
				return
			case msg := <-model.events:
				program.Send(msg)
			}
		}
	}()

	_, err := program.Run()
	pumpCancel()
	return err
}
