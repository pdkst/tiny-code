package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	"tiny-code/internal/agent"
	"tiny-code/internal/config"
	"tiny-code/internal/safety"
	"tiny-code/internal/session"
	"tiny-code/internal/slash"
	"tiny-code/internal/tools"
)

const (
	maxSuggestions  = 10
	statusBarHeight = 1
	inputBoxHeight  = 3
)

// overlay identifies which modal overlay is active
type overlay int

const (
	overlayNone overlay = iota
	overlaySession
	overlayMode
	overlayModel
	overlayProvider
	overlayAgent
	overlayPending
)

var pendingOptions = []string{"Apply", "Cancel", "Custom input"}

// Shared styles for list rendering (avoid re-creating per render cycle)
var (
	styleSelected = lipgloss.NewStyle().Foreground(lipgloss.Color("205")).Bold(true)
	styleItem     = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	styleCurrent  = lipgloss.NewStyle().Foreground(lipgloss.Color("14"))
	styleDim      = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	styleBold     = lipgloss.NewStyle().Bold(true)
	styleLabel    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))
	styleHint     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	styleError    = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	styleInfo     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
)

var modeList = []string{"read", "write", "plan", "bypass"}

type Runner interface {
	Run(context.Context, *session.State, string, func(agent.ToolCall), func(string) error) error
	Continue(context.Context, *session.State, func(agent.ToolCall), func(string) error) error
	// Compact summarizes and truncates the conversation (/compact).
	Compact(context.Context, *session.State) (string, error)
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
	ctx         context.Context
	runner      Runner
	manager     SessionManager
	store       SessionStore
	applier     FileApplier
	state       *session.State
	cfg         *config.Config
	input       textinput.Model
	viewport    viewport.Model
	status      string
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
	// Tool expansion
	expandedTools   map[int]bool
	currentResponse string
	thinkingPhase   int
	// Thinking display: blocks are expanded by default (zcode style — the
	// reasoning text stays readable); the map marks blocks the user collapsed.
	collapsedThinking map[int]bool
	thinkingContent   string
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
	md mdState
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
	// Workspace changes observed during the current agent turn, summarized in
	// a card when the run finishes.
	turnChanges   []changeEntry
	turnChangeIdx map[string]int
	// mouseJunkActive tracks an SGR mouse report whose ESC was parsed
	// separately, so its remaining chunks can be swallowed before typing.
	mouseJunkActive bool
	// mouseEnabled reports whether the TUI captures mouse events. Turning it
	// off (/mouse) releases the terminal's native select/copy.
	mouseEnabled bool
}

type outputMsg string
type errMsg struct{ err error }
type doneMsg struct{}
type toolMsg struct{ call agent.ToolCall }
type sessionsLoadedMsg struct{ sessions []session.Session }
type renderTickMsg time.Time
type compactMsg struct {
	summary string
	from    int // message count before compaction
	err     error
}
type memoryEditedMsg struct{ err error }

// toggleLine identifies a clickable toggle in the rendered viewport content.
// lineIndex is the session line index, or -1 for the streaming-thinking toggle
// and for synthesized live sub-agent cards (which carry paneID instead).
// splitX optionally splits a row into two click zones: content columns left
// of it trigger the primary action (e.g. open the file viewer), columns at or
// right of it fall back to the plain toggle (expand/collapse).
type toggleLine struct {
	kind      string // "thinking" | "tool" | "pending" | "subagent" | "fileview"
	lineIndex int
	splitX    int    // content column where the fallback zone starts; 0 = whole row
	paneID    string // sub-agent pane id for synthesized cards (lineIndex = -1)
}

func NewModel(ctx context.Context, runner Runner, manager SessionManager, store SessionStore, applier FileApplier, state *session.State, cfg *config.Config) Model {
	input := textinput.New()
	input.Placeholder = "Ask tiny-code"
	input.Focus()
	input.CharLimit = 20000
	input.Width = 80

	vp := viewport.New(80, 10)

	return Model{
		ctx:               ctx,
		runner:            runner,
		manager:           manager,
		store:             store,
		applier:           applier,
		state:             state,
		cfg:               cfg,
		input:             input,
		viewport:          vp,
		status:            buildStatus(cfg.Agent.Name, state.Model, state.Workspace, state.Mode, true),
		events:            make(chan tea.Msg, 256),
		expandedTools:     make(map[int]bool),
		collapsedThinking: make(map[int]bool),
		toggleTargets:     make(map[int]toggleLine),
		subPanes:          make(map[string]*subAgentPane),
		subAgentByLine:    make(map[int]string),
		turnChangeIdx:     make(map[string]int),
		mouseEnabled:      true,
	}
}

func buildStatus(agent, model, workspace, mode string, mouseEnabled bool) string {
	status := fmt.Sprintf("agent=%s model=%s mode=%s | %s", agent, model, mode, workspace)
	if !mouseEnabled {
		status += " | mouse=off(/mouse)"
	}
	return status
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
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

// --- overlay helpers ---

func (m *Model) closeOverlay() {
	m.overlay = overlayNone
	m.configStep = 0
	m.input.SetValue("")
	m.input.Placeholder = "Ask tiny-code"
}

func (m *Model) openOverlay(o overlay) {
	m.overlay = o
	m.closeSlashCompletion()
	m.input.SetValue("")
}

// --- mode update helper (shared by ShiftTab, /mode <name>, overlay Enter) ---

func (m *Model) updateMode(newMode string) {
	parsed := safety.ParseMode(newMode)
	m.state.Mode = string(parsed)
	if setter, ok := m.applier.(ModeSetter); ok {
		setter.SetMode(string(parsed))
	}
	_ = m.manager.UpdateMode(string(parsed))
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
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
	delete(m.collapsedThinking, -1)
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
	m.md = mdState{} // width changed: invalidate markdown cache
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
// the incoming events then fill.
func (m *Model) toggleSubPane(id string) {
	pane := m.subPanes[id]
	if pane == nil {
		pane = newSubAgentPane(id, "")
		m.subPanes[id] = pane
	}
	if m.activeSub == id {
		m.activeSub = ""
		return
	}
	m.activeSub = id
	m.fileView = nil // floating panes are mutually exclusive
	m.ensureSubPaneLayout(pane)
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
		badge := subPaneBadge{id: id, task: pane.task, running: pane.running, failed: pane.failed}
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
	width := max(20, m.floatPaneWidth()-4)
	pane.applyEvent(width, ev)
	// A finished background run announces itself in the conversation: the
	// dispatching turn may be long over, and the model only sees the report
	// once it calls task_output.
	if ev.Kind == "done" || ev.Kind == "error" {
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

// finishSubPanes stops panes whose run cannot report its own end after a main
// run finishes: synchronous runs finalize via their done event before the tool
// message, so only a lost event needs this net. Background runs outlive the
// turn and keep streaming until their own done/error event arrives.
func (m *Model) finishSubPanes() {
	width := max(20, m.floatPaneWidth()-4)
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
	m.activeSub = ""
	m.fileView = nil
	m.resetTurnChanges()
}

// revealPos advances a typewriter offset through s, adaptively: the reveal
// accelerates for long content so it always catches up shortly after the last
// chunk arrives. The returned offset is a rune boundary.
func revealPos(s string, pos int) int {
	if pos >= len(s) {
		return len(s)
	}
	pos += max(4, (len(s)-pos)/3)
	if pos > len(s) {
		pos = len(s)
	}
	for pos < len(s) && !utf8.RuneStart(s[pos]) {
		pos++
	}
	return pos
}

func (m *Model) renderLines() string {
	m.toggleTargets = make(map[int]toggleLine)
	badges, pending := m.subPaneBadges()
	content := renderConversation(convView{
		lines:             m.manager.CurrentLines(),
		streamText:        m.currentResponse,
		streamThinking:    m.thinkingContent,
		textPos:           m.typewriterPos,
		thinkPos:          m.thinkingTypewriterPos,
		busy:              m.busy,
		thinkPhase:        m.thinkingPhase,
		expandedTools:     m.expandedTools,
		collapsedThinking: m.collapsedThinking,
		thinkElapsed:      m.thinkingDuration(),
		md:                &m.md,
		width:             m.viewport.Width,
		targets:           m.toggleTargets,
		subAgentLines:     m.subAgentByLine,
		subBadges:         badges,
		pendingPanes:      pending,
	})
	return content
}

// visibleSlice returns s[:pos] snapped forward to a rune boundary, so the
// typewriter never cuts a multi-byte character in half.
func visibleSlice(s string, pos int) string {
	if pos >= len(s) {
		return s
	}
	for pos > 0 && pos < len(s) && !utf8.RuneStart(s[pos]) {
		pos++
	}
	return s[:pos]
}

// --- generic list rendering ---

func renderSelectList(header string, items []string, current string, selectedIndex int) string {
	lines := make([]string, 0, len(items)+1)
	lines = append(lines, styleBold.Render(header))

	for i, item := range items {
		line := item
		if item == current {
			line = styleCurrent.Render(item + " (current)")
		} else {
			line = styleItem.Render(item)
		}
		if i == selectedIndex {
			lines = append(lines, styleSelected.Render("> "+line))
		} else {
			lines = append(lines, "  "+line)
		}
	}

	return lipgloss.NewStyle().Padding(1, 2).Render(strings.Join(lines, "\n"))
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
		if m.currentResponse == "" && m.thinkingContent == "" && m.tickCount%4 == 0 {
			m.thinkingPhase = (m.thinkingPhase + 1) % 3
		}
		m.typewriterPos = revealPos(m.currentResponse, m.typewriterPos)
		m.thinkingTypewriterPos = revealPos(m.thinkingContent, m.thinkingTypewriterPos)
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
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.input.Width = max(20, msg.Width-4)
		m.applyLayout()
		return m, nil
	case tea.MouseMsg:
		return m.handleMouse(msg)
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
		m.appendLine(session.Line{
			Type:       "tool",
			ToolName:   msg.call.Name,
			ToolInput:  msg.call.Input,
			Duration:   msg.call.Duration.String(),
			ToolOutput: msg.call.Output,
			Failed:     !msg.call.Succeeded,
		})
		m.expandedTools[len(m.manager.CurrentLines())-1] = false
		if msg.call.SubAgentID != "" {
			lineIdx := len(m.manager.CurrentLines()) - 1
			m.subAgentByLine[lineIdx] = msg.call.SubAgentID
			// The done event normally finalizes the pane; do it defensively in
			// case the event was dropped or arrived before the tool line — but
			// not for an async dispatch, whose run is only just beginning.
			if pane := m.subPanes[msg.call.SubAgentID]; pane != nil && !msg.call.SubAgentAsync {
				pane.finalize()
				pane.running = false
				pane.repaint(max(20, pane.vp.Width), false)
			}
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
		m.resetStreaming()
		// Writes that already landed still count, even on a failed run.
		m.flushTurnChanges()
		if m.interrupted {
			// User-initiated interrupt already reported; don't stack a
			// "context canceled" error line on top of it.
			return m, nil
		}
		m.appendLine(session.Line{Type: "error", Content: msg.err.Error()})
		m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled) + " error"
		return m, nil
	case doneMsg:
		m.busy = false
		m.cancel = nil
		m.finishSubPanes()
		m.flushStreamingLine()
		m.flushTurnChanges()
		m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
		return m, nil
	case compactMsg:
		m.busy = false
		m.cancel = nil
		m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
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
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

// --- overlay key dispatch ---

func (m Model) handleOverlayKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.overlay {
	case overlaySession:
		return m.handleSessionKeys(msg)
	case overlayMode:
		return m.handleModeKeys(msg)
	case overlayModel:
		return m.handleModelKeys(msg)
	case overlayProvider:
		return m.handleConfigKeys(msg)
	case overlayAgent:
		return m.handleAgentKeys(msg)
	case overlayPending:
		return m.handlePendingKeys(msg)
	}
	return m, nil
}

// --- normal key handling (no overlay active) ---

func (m Model) handleNormalKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyCtrlC:
		return m, tea.Quit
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
			m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled) + " interrupted"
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
	case tea.KeyUp:
		m.viewport.LineUp(1)
		return m, nil
	case tea.KeyDown:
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
	}
	// Pass unhandled keys to input for typing. The input keeps full readline
	// editing (←/→ word jumps via ctrl+b/f style bindings, ctrl+a/e home/end,
	// ctrl+k/u/w cut, ctrl+v paste, terminal-native copy via mouse selection).
	// Only ↑/↓ and PgUp/PgDn are reserved above for history scrolling.
	if msg.Type == tea.KeyRunes && msg.Paste {
		msg.Runes = sanitizePastedRunes(msg.Runes)
	}
	// Strip SGR mouse-sequence remnants. When a mouse report (e.g. wheel
	// "ESC[<64;156;19M") is split across reads — common over remote/relay
	// terminals — the ESC parses as Esc and the body types into the input as
	// garbage like "[<64;156;19M". The body can also arrive merged with the
	// user's next keystrokes in one message ("[<64;102;20Mhello"), so the
	// remnant is stripped as a prefix and only the remainder is typed.
	if msg.Type == tea.KeyRunes {
		s := string(msg.Runes)
		if rest, matched, terminated := stripMouseRemnant(s, m.mouseJunkActive); matched {
			m.mouseJunkActive = !terminated
			if rest == "" {
				return m, nil
			}
			msg.Runes = []rune(rest)
		} else {
			m.mouseJunkActive = false // not a continuation after all
		}
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.refreshSlashCompletion()
	return m, cmd
}

// stripMouseRemnant removes a leading SGR mouse-report body from s. Such a
// remnant is what's left of "ESC[<b;x;yM" when the ESC is parsed as a separate
// Esc key: "[<b;x;y" prefix (midSequence=false) or a bare continuation
// "b;x;y" (midSequence=true, from a previous incomplete chunk). It returns
// the remaining text after the remnant, whether s started like one, and
// whether the terminating M/m was seen (false means more chunks may follow).
func stripMouseRemnant(s string, midSequence bool) (rest string, matched bool, terminated bool) {
	body := s
	if !midSequence {
		if len(s) < 3 || !strings.HasPrefix(s, "[<") {
			return s, false, false
		}
		body = s[2:]
	}
	if body == "" {
		return s, false, false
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

// sanitizePastedRunes flattens a bracketed paste for the single-line input:
// newlines/carriage returns become spaces and other control bytes are dropped,
// so a multi-line paste can never garble the input box.
func sanitizePastedRunes(runes []rune) []rune {
	out := make([]rune, 0, len(runes))
	for _, r := range runes {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			out = append(out, ' ')
		case r >= 0x20:
			out = append(out, r)
		}
	}
	return out
}

// toggleMouse flips mouse capture: on = click/wheel interaction, off = the
// terminal's native text selection and copy work again.
func (m *Model) toggleMouse() tea.Cmd {
	m.mouseEnabled = !m.mouseEnabled
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
	if m.mouseEnabled {
		m.appendLine(session.Line{Type: "system", Content: "mouse capture on — click & wheel active (/mouse to toggle)"})
		return func() tea.Msg { return tea.EnableMouseCellMotion() }
	}
	m.appendLine(session.Line{Type: "system", Content: "mouse capture off — native select/copy restored; scroll with ↑/↓ PgUp/PgDn (/mouse to toggle)"})
	return func() tea.Msg { return tea.DisableMouse() }
}

// --- Enter key handling ---

func (m Model) handleEnterKey() (tea.Model, tea.Cmd) {
	// Enter with the slash popup open commits the highlighted suggestion
	// first, so "/m" + Enter runs the selected /mode or /model instead of
	// submitting the raw prefix.
	if m.slashOpen && len(m.slashSuggestions) > 0 {
		m.applyCurrentSlashSuggestion()
	}
	emptyInput := strings.TrimSpace(m.input.Value()) == ""
	// Streaming thinking stays toggleable while the agent runs (this is when
	// users most often want to hide the live thinking text or peek at it —
	// it starts expanded, zcode style).
	if m.pending == nil && emptyInput && m.busy && m.thinkingContent != "" {
		m.collapsedThinking[-1] = !m.collapsedThinking[-1]
		m.updateViewportStreaming()
		return m, nil
	}
	// Tool/thinking expansion when input is empty
	if !m.busy && m.pending == nil && emptyInput {
		lines := m.manager.CurrentLines()
		if len(lines) > 0 && m.viewport.AtBottom() {
			// Try thinking expansion first (more specific)
			for i := len(lines) - 1; i >= 0; i-- {
				if lines[i].Type == "assistant" && lines[i].Thinking != "" {
					m.collapsedThinking[i] = !m.collapsedThinking[i]
					m.updateViewportStreaming()
					return m, nil
				}
			}
			// Then try tool expansion (file tools open the floating viewer)
			for i := len(lines) - 1; i >= 0; i-- {
				if lines[i].Type == "tool" {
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
		return m, nil
	}

	value := strings.TrimSpace(m.input.Value())
	if value == "" {
		return m, nil
	}

	// Handle slash commands
	if strings.HasPrefix(value, "/") {
		result := slash.Handle(value, m.state.Mode)
		if result.Handled {
			return m.handleSlashResult(value, result)
		}
	}

	// Regular input - run through agent
	return m.startAgent(value)
}

// --- mouse handling ---

// handleMouse routes mouse input: wheel scrolls the pane under the cursor
// (main chat or floating pane), and clicks toggle collapsible blocks —
// thinking, tool output, a sub_agent line which opens/closes its floating
// replay pane, or a file tool card which opens/closes the floating file
// viewer.
func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if !m.mouseEnabled {
		return m, nil
	}
	// Wheel events come through as press + wheel buttons.
	if msg.Action == tea.MouseActionPress {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.scrollAt(msg.X, -3)
			return m, nil
		case tea.MouseButtonWheelDown:
			m.scrollAt(msg.X, 3)
			return m, nil
		}
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	if m.overlay != overlayNone {
		return m, nil
	}
	// Clicks right of the main viewport belong to the floating pane. The file
	// viewer has no inner toggles (its rows are plain content), so clicks are
	// only meaningful in a sub-agent replay pane.
	if m.floatOpen() && msg.X >= m.width-m.floatPaneWidth() {
		pane := m.activePane()
		if pane == nil {
			return m, nil
		}
		vr := msg.Y - 2 // status bar + pane header
		if vr < 0 || vr >= pane.vp.Height {
			return m, nil
		}
		target, ok := pane.targets[vr+pane.vp.YOffset]
		if !ok {
			return m, nil
		}
		switch target.kind {
		case "thinking":
			pane.collapsedThinking[target.lineIndex] = !pane.collapsedThinking[target.lineIndex]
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
	case "thinking":
		m.collapsedThinking[target.lineIndex] = !m.collapsedThinking[target.lineIndex]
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
		// Left of the split = filename zone: open the floating viewer.
		// At or right of it: expand/collapse the output in place.
		if msg.X-1 < target.splitX {
			m.openFileView(target.lineIndex)
		} else {
			m.expandedTools[target.lineIndex] = !m.expandedTools[target.lineIndex]
			m.updateViewportStreaming()
		}
		return m, nil
	}
	m.updateViewportStreaming()
	return m, nil
}

// scrollAt scrolls the main viewport or the floating pane depending on which
// half of the terminal the wheel event landed in.
func (m *Model) scrollAt(x, lines int) {
	if m.floatOpen() && x >= m.width-m.floatPaneWidth() {
		if fv := m.fileView; fv != nil {
			if lines < 0 {
				fv.vp.LineUp(-lines)
			} else {
				fv.vp.LineDown(lines)
			}
			return
		}
		if pane := m.activePane(); pane != nil {
			if lines < 0 {
				pane.vp.LineUp(-lines)
			} else {
				pane.vp.LineDown(lines)
			}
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

func (m Model) startAgent(value string) (tea.Model, tea.Cmd) {
	m.appendLine(session.Line{Type: "user", Content: value})
	// Auto-name session with first user message
	if m.manager.Current().Name == "" {
		truncated := value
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
		m.appendLine(session.Line{Type: "error", Content: "api_key not configured - set it in ~/.tinycode/keys.json or env TINY_CODE_API_KEY"})
		return m, nil
	}
	m.busy = true
	m.interrupted = false
	m.state.Interrupted = false
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled) + " running"
	runCtx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	go func(input string) {
		err := m.runner.Run(runCtx, m.state, input, func(call agent.ToolCall) {
			m.events <- toolMsg{call: call}
		}, func(chunk string) error {
			m.events <- outputMsg(chunk)
			return nil
		})
		if err != nil {
			m.events <- errMsg{err: err}
			return
		}
		m.events <- doneMsg{}
	}(value)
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
		m.appendLine(session.Line{Type: "error", Content: "api_key not configured - set it in ~/.tinycode/keys.json or env TINY_CODE_API_KEY"})
		return m, nil
	}
	if len(m.state.Messages) == 0 {
		m.appendLine(session.Line{Type: "system", Content: "nothing to compact: the conversation is empty"})
		return m, nil
	}
	from := len(m.state.Messages)
	m.busy = true
	m.interrupted = false
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled) + " compacting"
	runCtx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	go func() {
		summary, err := m.runner.Compact(runCtx, m.state)
		m.events <- compactMsg{summary: summary, from: from, err: err}
	}()
	return m, m.startRenderTick()
}

// --- overlay key handlers ---

func (m Model) handleSessionKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.closeOverlay()
		return m, nil
	case tea.KeyUp:
		if m.sessionIndex > 0 {
			m.sessionIndex--
		}
		return m, nil
	case tea.KeyDown:
		maxIndex := len(m.sessionList)
		if m.sessionIndex < maxIndex {
			m.sessionIndex++
		}
		return m, nil
	case tea.KeyEnter:
		// index 0 = new session, index 1+ = existing session
		if m.sessionIndex == 0 {
			sess, err := m.manager.NewSession(m.state.Mode, m.state.Model, m.state.Workspace)
			if err != nil {
				m.appendLine(session.Line{Type: "error", Content: err.Error()})
			} else {
				m.state.Messages = nil
				m.updateMode(sess.Mode)
				m.updateViewport()
			}
		} else if len(m.sessionList) > 0 && m.sessionIndex-1 < len(m.sessionList) {
			sess := m.sessionList[m.sessionIndex-1]
			_, err := m.manager.SwitchSession(sess.ID)
			if err != nil {
				m.appendLine(session.Line{Type: "error", Content: err.Error()})
			} else {
				m.state.Messages = session.LinesToMessages(m.manager.CurrentLines())
				m.updateMode(sess.Mode)
				m.updateViewport()
			}
		}
		m.closeOverlay()
		return m, nil
	case tea.KeyRunes:
		if len(msg.Runes) == 1 && msg.Runes[0] == 'q' {
			m.closeOverlay()
			return m, nil
		}
	}
	return m, nil
}

// --- pending write overlay handler ---

func (m Model) handlePendingKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		// Esc = cancel pending, let user type freely (same as "Custom input")
		m.handlePendingCancel()
		return m, nil
	case tea.KeyUp:
		if m.pendingIndex > 0 {
			m.pendingIndex--
		}
		return m, nil
	case tea.KeyDown:
		if m.pendingIndex < len(pendingOptions)-1 {
			m.pendingIndex++
		}
		return m, nil
	case tea.KeyEnter:
		return m.handlePendingConfirm()
	}
	return m, nil
}

func (m Model) handlePendingConfirm() (tea.Model, tea.Cmd) {
	selected := pendingOptions[m.pendingIndex]
	pending := m.pending
	m.pending = nil
	m.pendingIndex = 0
	m.closeOverlay()

	switch selected {
	case "Apply":
		if err := m.applier.ApplyWrite(pending.Path, pending.Content); err != nil {
			m.appendLine(session.Line{Type: "error", Content: err.Error()})
			if pending.ToolUseID != "" {
				m.state.UpdateToolResult(pending.ToolUseID, fmt.Sprintf("error: %s", err.Error()), true)
			}
		} else {
			m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("已写入 %s", pending.Path)})
			m.recordChange(appliedWriteChange(pending))
			if pending.ToolUseID != "" {
				m.state.UpdateToolResult(pending.ToolUseID, fmt.Sprintf("wrote %s", pending.Path), false)
			}
		}
		// Continue the agent loop for LLM-generated tool calls
		if pending.ToolUseID != "" {
			return m.startAgentContinue()
		}
		return m, nil
	case "Cancel":
		m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("已取消写入 %s", pending.Path)})
		if pending.ToolUseID != "" {
			m.state.UpdateToolResult(pending.ToolUseID, fmt.Sprintf("cancelled write to %s", pending.Path), false)
			return m.startAgentContinue()
		}
		return m, nil
	case "Custom input":
		// Cancel pending, close overlay, let user type freely — no continuation
		m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("已取消写入 %s", pending.Path)})
		if pending.ToolUseID != "" {
			m.state.UpdateToolResult(pending.ToolUseID, fmt.Sprintf("cancelled write to %s", pending.Path), false)
		}
		return m, nil
	}
	return m, nil
}

func (m Model) handlePendingCancel() {
	path := ""
	if m.pending != nil {
		path = m.pending.Path
	}
	m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("已取消写入 %s", path)})
	if m.pending != nil && m.pending.ToolUseID != "" {
		m.state.UpdateToolResult(m.pending.ToolUseID, fmt.Sprintf("cancelled write to %s", path), false)
	}
	m.pending = nil
	m.pendingIndex = 0
	m.closeOverlay()
}

func (m Model) startAgentContinue() (tea.Model, tea.Cmd) {
	m.busy = true
	m.resetStreaming()
	m.tickCount = 0
	m.interrupted = false
	m.state.Interrupted = false
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled) + " running"
	runCtx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	go func() {
		err := m.runner.Continue(runCtx, m.state, func(call agent.ToolCall) {
			m.events <- toolMsg{call: call}
		}, func(chunk string) error {
			m.events <- outputMsg(chunk)
			return nil
		})
		if err != nil {
			m.events <- errMsg{err: err}
			return
		}
		m.events <- doneMsg{}
	}()
	return m, m.startRenderTick()
}

func (m Model) handleModeKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.closeOverlay()
		return m, nil
	case tea.KeyUp:
		if m.modeIndex > 0 {
			m.modeIndex--
		}
		return m, nil
	case tea.KeyDown:
		if m.modeIndex < len(modeList)-1 {
			m.modeIndex++
		}
		return m, nil
	case tea.KeyEnter:
		m.updateMode(modeList[m.modeIndex])
		m.closeOverlay()
		return m, nil
	}
	return m, nil
}

// modelSelectLabel renders a model row as "Display Name (id) [thinking, vision]".
func modelSelectLabel(info config.ModelInfo) string {
	name := info.DisplayName
	if name == "" {
		name = info.ID
	}
	label := name + " (" + info.ID + ")"
	var caps []string
	if info.Thinking {
		caps = append(caps, "thinking")
	}
	if info.Vision {
		caps = append(caps, "vision")
	}
	if len(caps) > 0 {
		label += " [" + strings.Join(caps, ", ") + "]"
	}
	return label
}

func (m Model) handleModelKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	models := m.cfg.ModelList()
	if len(models) == 0 {
		m.closeOverlay()
		return m, nil
	}
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.closeOverlay()
		return m, nil
	case tea.KeyUp:
		if m.modelIndex > 0 {
			m.modelIndex--
		}
		return m, nil
	case tea.KeyDown:
		if m.modelIndex < len(models)-1 {
			m.modelIndex++
		}
		return m, nil
	case tea.KeyEnter:
		selected := models[m.modelIndex]
		m.cfg.Model.Name = selected.ID
		m.state.Model = selected.ID
		m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
		if err := m.cfg.SaveConfigToDisk(); err != nil {
			m.appendLine(session.Line{Type: "error", Content: fmt.Sprintf("save config: %v", err)})
		}
		m.closeOverlay()
		return m, nil
	}
	return m, nil
}

// agentSelectLabel renders an agent row as "name — description".
func agentSelectLabel(def config.AgentDef) string {
	if def.Description == "" {
		return def.Name
	}
	return def.Name + " — " + def.Description
}

func (m Model) handleAgentKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	agents := m.cfg.AgentList()
	if len(agents) == 0 {
		m.closeOverlay()
		return m, nil
	}
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.closeOverlay()
		return m, nil
	case tea.KeyUp:
		if m.agentIndex > 0 {
			m.agentIndex--
		}
		return m, nil
	case tea.KeyDown:
		if m.agentIndex < len(agents)-1 {
			m.agentIndex++
		}
		return m, nil
	case tea.KeyEnter:
		selected := agents[m.agentIndex]
		if !m.cfg.SetAgent(selected.Name) {
			m.appendLine(session.Line{Type: "error", Content: fmt.Sprintf("unknown agent: %s", selected.Name)})
		} else {
			m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("switched to agent %s", selected.Name)})
			if err := m.cfg.SaveConfigToDisk(); err != nil {
				m.appendLine(session.Line{Type: "error", Content: fmt.Sprintf("save agent: %v", err)})
			}
			m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
		}
		m.closeOverlay()
		return m, nil
	}
	return m, nil
}

func (m Model) handleConfigKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.configStep {
	case 1: // Selecting provider from list
		providers := m.cfg.ProviderList()
		if len(providers) == 0 {
			m.closeOverlay()
			return m, nil
		}
		switch msg.Type {
		case tea.KeyEsc, tea.KeyCtrlC:
			m.closeOverlay()
			return m, nil
		case tea.KeyUp:
			if m.providerIndex > 0 {
				m.providerIndex--
			}
			return m, nil
		case tea.KeyDown:
			if m.providerIndex < len(providers)-1 {
				m.providerIndex++
			}
			return m, nil
		case tea.KeyEnter:
			selected := providers[m.providerIndex]
			m.configProvider = selected
			m.configStep = 2
			m.input.SetValue("")
			m.input.Placeholder = "Enter base URL (optional, Enter to skip)"
			return m, nil
		}
		return m, nil

	case 2: // Entering base URL
		switch msg.Type {
		case tea.KeyEsc, tea.KeyCtrlC:
			m.closeOverlay()
			return m, nil
		case tea.KeyEnter:
			url := strings.TrimSpace(m.input.Value())
			if url != "" {
				m.cfg.SetProviderURL(m.configProvider, url)
			}
			m.configStep = 3
			m.input.SetValue("")
			m.input.Placeholder = "Enter API key"
			return m, nil
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd

	case 3: // Entering API key
		switch msg.Type {
		case tea.KeyEsc, tea.KeyCtrlC:
			m.closeOverlay()
			return m, nil
		case tea.KeyEnter:
			key := strings.TrimSpace(m.input.Value())
			if key != "" {
				m.cfg.SetProviderKey(m.configProvider, key)
			}
			// Switch to the configured provider and update model
			m.cfg.Provider.Type = m.configProvider
			models := m.cfg.ModelList()
			if len(models) > 0 {
				m.cfg.Model.Name = models[0].ID
				m.state.Model = models[0].ID
			}
			m.state.Mode = m.cfg.Mode
			if err := m.cfg.SaveKeysToDisk(); err != nil {
				m.appendLine(session.Line{Type: "error", Content: fmt.Sprintf("save keys: %v", err)})
			}
			if err := m.cfg.SaveConfigToDisk(); err != nil {
				m.appendLine(session.Line{Type: "error", Content: fmt.Sprintf("save config: %v", err)})
			}
			if m.cfg.APIKey() != "" {
				m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("provider %s configured", m.configProvider)})
			}
			m.closeOverlay()
			m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled)
			return m, nil
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

// --- slash completion ---

func (m Model) handleSlashKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyTab:
		m.applyCurrentSlashSuggestion()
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

func (m *Model) refreshSlashCompletion() {
	if m.pending != nil || m.busy || m.overlay != overlayNone {
		m.closeSlashCompletion()
		return
	}
	currentInput := m.input.Value()
	if currentInput == m.lastSlashInput && m.slashOpen {
		return
	}
	m.lastSlashInput = currentInput
	suggestions := slash.Complete(currentInput)
	if len(suggestions) == 0 {
		m.closeSlashCompletion()
		return
	}
	m.slashSuggestions = suggestions
	m.slashOpen = true
	if m.slashIndex >= len(m.slashSuggestions) {
		m.slashIndex = 0
	}
	m.slashRender = buildSlashRender(m.slashSuggestions, m.slashIndex)
}

func (m *Model) closeSlashCompletion() {
	m.slashSuggestions = nil
	m.slashIndex = 0
	m.slashOpen = false
	m.lastSlashInput = ""
	m.slashRender = ""
}

func (m *Model) applyCurrentSlashSuggestion() {
	if !m.slashOpen || len(m.slashSuggestions) == 0 {
		return
	}
	m.input.SetValue(slash.ApplySuggestion(m.input.Value(), m.slashSuggestions[m.slashIndex]))
	m.input.CursorEnd()
	m.refreshSlashCompletion()
}

// --- View rendering ---

func (m Model) View() string {
	statusStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("15")).
		Background(lipgloss.Color("62")).
		Padding(0, 1).
		Width(m.width)
	statusBar := statusStyle.Render(m.status)

	inputView := m.inputStyle().Render(m.input.View())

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
	// Floating pane hovers over the right side: overlay instead of reflow.
	if block, w := m.renderFloatPane(); block != "" {
		body = overlayRight(body, block, m.width, w)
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

func (m Model) renderOverlay() string {
	switch m.overlay {
	case overlaySession:
		return m.renderSessionList()
	case overlayMode:
		return renderSelectList("Select mode (↑↓ select, Enter confirm, Esc cancel):", modeList, m.state.Mode, m.modeIndex)
	case overlayModel:
		models := m.cfg.ModelList()
		labels := make([]string, len(models))
		current := ""
		for i, info := range models {
			labels[i] = modelSelectLabel(info)
			if info.ID == m.state.Model {
				current = labels[i]
			}
		}
		return renderSelectList("Select model (↑↓ select, Enter confirm, Esc cancel):", labels, current, m.modelIndex)
	case overlayProvider:
		return m.renderConfigStep()
	case overlayAgent:
		agents := m.cfg.AgentList()
		labels := make([]string, len(agents))
		current := ""
		for i, def := range agents {
			labels[i] = agentSelectLabel(def)
			if def.Name == m.cfg.Agent.Name {
				current = labels[i]
			}
		}
		return renderSelectList("Select agent (↑↓ select, Enter confirm, Esc cancel):", labels, current, m.agentIndex)
	case overlayPending:
		return renderSelectList("Pending write (↑↓ select, Enter confirm, Esc cancel):", pendingOptions, "", m.pendingIndex)
	}
	return ""
}

func (m Model) renderConfigStep() string {
	switch m.configStep {
	case 1:
		return renderSelectList("Select provider (↑↓ select, Enter confirm, Esc cancel):", m.cfg.ProviderList(), m.cfg.Provider.Type, m.providerIndex)
	case 2:
		return m.renderConfigPrompt("Base URL for "+m.configProvider, "Type below, Enter to submit (empty = keep default), Esc to cancel")
	case 3:
		return m.renderConfigPrompt("API key for "+m.configProvider, "Type below, Enter to submit, Esc to cancel")
	}
	return ""
}

func (m Model) renderConfigPrompt(label, hint string) string {
	return lipgloss.NewStyle().Padding(1, 2).Render(strings.Join([]string{
		styleLabel.Render(label),
		styleHint.Render(hint),
	}, "\n"))
}

// defaultSessionIndex 默认选中第一条历史（索引 1）；无历史时停在 "new session"（索引 0）。
func (m Model) defaultSessionIndex() int {
	if len(m.sessionList) > 0 {
		return 1
	}
	return 0
}

// sessionVisibleCount 计算浮层里能完整显示的会话条数（每条占 2 行）。
// 固定开销 = 状态栏 + 输入框 + 上下 padding 2 行 + 标题 + "new session" + 空行；
// 高度未知或过小时至少显示 3 条。
func (m Model) sessionVisibleCount() int {
	overhead := statusBarHeight + inputBoxHeight + 5
	return max(3, (m.height-overhead)/2)
}

func (m Model) renderSessionList() string {
	items := make([]string, 0, len(m.sessionList)*2+4)
	items = append(items, styleBold.Render("Sessions (↑↓ select, Enter confirm, Esc/q cancel):"))

	// "new session" always at top (index 0)
	newLine := "new session"
	if m.sessionIndex == 0 {
		items = append(items, styleSelected.Render("> "+newLine))
	} else {
		items = append(items, styleItem.Render("  "+newLine))
	}
	items = append(items, "") // spacer

	if len(m.sessionList) == 0 {
		items = append(items, styleDim.Render("  No saved sessions"))
	} else {
		// 历史过多时只渲染选中项附近的窗口，避免超出屏幕
		visible := m.sessionVisibleCount()
		n := len(m.sessionList)
		start := 0
		if n > visible {
			start = min(max(m.sessionIndex-1-visible/2, 0), n-visible)
		}
		end := min(start+visible, n)
		for i := start; i < end; i++ {
			sess := m.sessionList[i]
			displayIdx := i + 1
			isSelected := displayIdx == m.sessionIndex
			prefix := "  "
			if isSelected {
				prefix = "> "
			}
			name := sess.Name
			if name == "" {
				name = sess.ID
			}
			nameLine := prefix + name
			if isSelected {
				items = append(items, styleSelected.Render(nameLine))
			} else {
				items = append(items, styleItem.Render(nameLine))
			}
			timeStr := sess.UpdatedAt.Format("2006-01-02 15:04")
			metaLine := fmt.Sprintf("    %s [%s] %s", timeStr, sess.Mode, sess.Model)
			items = append(items, styleInfo.Render(metaLine))
		}
	}

	return lipgloss.NewStyle().Padding(1, 2).Render(strings.Join(items, "\n"))
}

func (m Model) renderSlashCompletion() string {
	return m.slashRender
}

func buildSlashRender(suggestions []slash.Suggestion, selectedIndex int) string {
	if len(suggestions) == 0 {
		return ""
	}
	items := make([]string, 0, min(len(suggestions), maxSuggestions))
	for i, suggestion := range suggestions {
		if i >= maxSuggestions {
			break
		}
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

func (m Model) inputStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("62")).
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

func Run(ctx context.Context, runner Runner, manager SessionManager, store SessionStore, applier FileApplier, state *session.State, cfg *config.Config) error {
	if !isTerminal() {
		return RunLineMode(ctx, runner, manager, store, applier, state, cfg, os.Stdin, os.Stdout)
	}
	// Start with a new session on every launch
	_, _ = manager.NewSession(state.Mode, state.Model, state.Workspace)
	model := NewModel(ctx, runner, manager, store, applier, state, cfg)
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
