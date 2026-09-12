package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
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
	// Thinking display
	expandedThinking map[int]bool
	thinkingContent  string
	// Clickable toggle targets: viewport content line -> toggle kind
	toggleTargets map[int]toggleLine
	// Typewriter effect (byte offsets, always snapped to rune boundaries)
	typewriterPos         int
	thinkingTypewriterPos int
	// thinkingTouched is set once the user manually toggles the streaming
	// thinking block; auto expand/collapse stops touching it afterwards.
	thinkingTouched bool
	tickCount       int
	// Markdown render cache keyed by content, valid for one width
	md mdState
	// Last content pushed into the viewport (skip redundant re-wraps)
	lastViewport string
	// Pending write overlay
	pendingIndex int
	// Sub-agent panes: replay of each delegated run, shown on the right side
	subPanes       map[string]*subAgentPane
	subAgentByLine map[int]string // session line index -> sub-agent pane id
	activeSub      string         // pane id currently displayed ("" = none)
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
// lineIndex is the session line index, or -1 for the streaming-thinking toggle.
type toggleLine struct {
	kind      string // "thinking" | "tool"
	lineIndex int
}

func NewModel(ctx context.Context, runner Runner, manager SessionManager, store SessionStore, applier FileApplier, state *session.State, cfg *config.Config) Model {
	input := textinput.New()
	input.Placeholder = "Ask tiny-code"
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
		toggleTargets:    make(map[int]toggleLine),
		subPanes:         make(map[string]*subAgentPane),
		subAgentByLine:   make(map[int]string),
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
		m.sessionIndex = 0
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

// --- sub-agent panes & layout ---

// subPaneWidth is the terminal width reserved for the sub-agent replay pane.
func (m *Model) subPaneWidth() int {
	return max(40, m.width*2/5)
}

// applyLayout sizes the main viewport (and the active sub-agent pane) for the
// current terminal size and pane state, then repaints both. The user's scroll
// position survives the relayout — opening a pane while reading history must
// not yank the view to the bottom.
func (m *Model) applyLayout() {
	if m.width <= 0 {
		return
	}
	prevYOffset := m.viewport.YOffset
	wasAtBottom := m.viewport.AtBottom()
	vpW := m.width - 4
	if m.activeSub != "" {
		vpW = m.width - m.subPaneWidth() - 4
	}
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
	if pane := m.activePane(); pane != nil {
		pane.vp = viewport.New(max(20, m.subPaneWidth()-4), max(4, vpH-1))
		pane.repaint(max(20, m.subPaneWidth()-4), true)
	}
}

func (m *Model) activePane() *subAgentPane {
	if m.activeSub == "" {
		return nil
	}
	return m.subPanes[m.activeSub]
}

// toggleSubPane opens/closes the replay pane for a sub-agent run. Clicking a
// different sub_agent line switches panes.
func (m *Model) toggleSubPane(id string) {
	if pane := m.subPanes[id]; pane == nil {
		return
	}
	if m.activeSub == id {
		m.activeSub = ""
	} else {
		m.activeSub = id
	}
	m.applyLayout()
}

// applySubAgentEvent folds a streamed sub-agent progress event into its pane.
func (m *Model) applySubAgentEvent(ev subAgentEvent) {
	pane := m.subPanes[ev.ID]
	if pane == nil {
		pane = newSubAgentPane(ev.ID, ev.Task)
		m.subPanes[ev.ID] = pane
	}
	width := max(20, m.subPaneWidth()-4)
	pane.applyEvent(width, ev)
	// Newly opened pane may not have a viewport yet (if it was never shown
	// the pane is rendered lazily on open via applyLayout).
}

// finishSubPanes stops all panes after a run ends.
func (m *Model) finishSubPanes() {
	width := max(20, m.subPaneWidth()-4)
	for _, pane := range m.subPanes {
		if pane.running {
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
}

// renderSubPane renders the active sub-agent pane block (header + replay).
func (m *Model) renderSubPane() string {
	pane := m.activePane()
	if pane == nil {
		return ""
	}
	title := truncStr("sub-agent: "+pane.task, m.subPaneWidth()-6)
	state := "running"
	if !pane.running {
		state = "done"
	}
	header := lipgloss.NewStyle().
		Foreground(lipgloss.Color("15")).
		Background(lipgloss.Color("62")).
		Padding(0, 1).
		Width(m.subPaneWidth()).
		Render(fmt.Sprintf("%s (%s, click sub_agent line to close)", title, state))
	bodyStyle := lipgloss.NewStyle().
		Border(lipgloss.NormalBorder(), false, true, false, true).
		BorderForeground(lipgloss.Color("62"))
	body := bodyStyle.Render(pane.vp.View())
	return header + "\n" + body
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
	content := renderConversation(convView{
		lines:            m.manager.CurrentLines(),
		streamText:       m.currentResponse,
		streamThinking:   m.thinkingContent,
		textPos:          m.typewriterPos,
		thinkPos:         m.thinkingTypewriterPos,
		busy:             m.busy,
		thinkPhase:       m.thinkingPhase,
		expandedTools:    m.expandedTools,
		expandedThinking: m.expandedThinking,
		md:               &m.md,
		width:            m.viewport.Width,
		targets:          m.toggleTargets,
		subAgentLines:    m.subAgentByLine,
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
		// the response completes.
		if !m.busy {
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
		m.sessionList = msg.sessions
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
			// Auto-show thinking while it streams (unless the user took over).
			if m.thinkingContent == "" && !m.thinkingTouched {
				m.expandedThinking[-1] = true
			}
			m.thinkingContent += chunk
		} else {
			// Answer text started — collapse the thinking block back to its
			// toggle, unless the user toggled it manually.
			if m.currentResponse == "" && m.thinkingContent != "" && !m.thinkingTouched {
				m.expandedThinking[-1] = false
			}
			m.currentResponse += content
		}
		return m, nil
	case toolMsg:
		// Finalize any pending streaming text before appending the tool line,
		// so the text appears above the tool call in correct order.
		if m.currentResponse != "" || m.thinkingContent != "" {
			content := m.currentResponse
			m.currentResponse = ""
			thinking := m.thinkingContent
			m.thinkingContent = ""
			m.appendLine(session.Line{Type: "assistant", Content: content, Thinking: thinking})
		}
		// Reset streaming state so the next segment types out from scratch.
		m.typewriterPos = 0
		m.thinkingTypewriterPos = 0
		m.thinkingTouched = false
		delete(m.expandedThinking, -1)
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
			// case the event was dropped or arrived before the tool line.
			if pane := m.subPanes[msg.call.SubAgentID]; pane != nil {
				pane.finalize()
				pane.running = false
				pane.repaint(max(20, pane.vp.Width), false)
			}
		}
		if msg.call.Pending != nil {
			if msg.call.Pending.IsNew || m.state.Mode == "bypass" {
				if err := m.applier.ApplyWrite(msg.call.Pending.Path, msg.call.Pending.Content); err != nil {
					m.appendLine(session.Line{Type: "error", Content: err.Error()})
				} else {
					m.appendLine(session.Line{Type: "system", Content: "wrote " + msg.call.Pending.Path})
				}
			} else {
				m.pending = msg.call.Pending
				m.pendingIndex = 0
				m.appendLine(session.Line{Type: "pending", Content: msg.call.Pending.Diff})
				m.openOverlay(overlayPending)
			}
		}
		return m, nil
	case errMsg:
		m.busy = false
		m.cancel = nil
		m.finishSubPanes()
		m.currentResponse = ""
		m.typewriterPos = 0
		m.thinkingContent = ""
		m.thinkingTypewriterPos = 0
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
		if m.currentResponse != "" || m.thinkingContent != "" {
			m.typewriterPos = len(m.currentResponse)
			content := m.currentResponse
			m.currentResponse = ""
			thinking := m.thinkingContent
			m.thinkingContent = ""
			m.appendLine(session.Line{Type: "assistant", Content: content, Thinking: thinking})
		}
		m.thinkingTypewriterPos = 0
		m.thinkingTouched = false
		delete(m.expandedThinking, -1)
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
			if m.currentResponse != "" || m.thinkingContent != "" {
				content := m.currentResponse
				thinking := m.thinkingContent
				m.currentResponse = ""
				m.thinkingContent = ""
				m.typewriterPos = 0
				m.thinkingTypewriterPos = 0
				m.thinkingTouched = false
				delete(m.expandedThinking, -1)
				m.appendLine(session.Line{Type: "assistant", Content: content, Thinking: thinking})
			}
			m.state.Interrupted = true
			m.appendLine(session.Line{Type: "system", Content: "[interrupt] cancelled"})
			m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode, m.mouseEnabled) + " interrupted"
			return m, nil
		}
		if m.slashOpen {
			m.closeSlashCompletion()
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
	// users most often want to peek at or hide the live thinking text).
	if m.pending == nil && emptyInput && m.busy && m.thinkingContent != "" {
		m.thinkingTouched = true
		m.expandedThinking[-1] = !m.expandedThinking[-1]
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
					m.expandedThinking[i] = !m.expandedThinking[i]
					m.updateViewportStreaming()
					return m, nil
				}
			}
			// Then try tool expansion
			for i := len(lines) - 1; i >= 0; i-- {
				if lines[i].Type == "tool" {
					m.expandedTools[i] = !m.expandedTools[i]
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
// (main chat or sub-agent pane), and clicks toggle collapsible blocks —
// thinking, tool output, or a sub_agent line which opens/closes its replay
// pane on the right side.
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
	// Clicks right of the main viewport belong to the sub-agent pane.
	if pane := m.activePane(); pane != nil && msg.X >= m.width-m.subPaneWidth() {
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
	case "thinking":
		m.expandedThinking[target.lineIndex] = !m.expandedThinking[target.lineIndex]
		if target.lineIndex == -1 {
			// Manual toggle on the streaming block: stop auto expand/collapse.
			m.thinkingTouched = true
		}
	case "tool":
		m.expandedTools[target.lineIndex] = !m.expandedTools[target.lineIndex]
	case "pending":
		m.expandedTools[target.lineIndex] = !m.expandedTools[target.lineIndex]
	case "subagent":
		if id := m.subAgentByLine[target.lineIndex]; id != "" {
			m.toggleSubPane(id)
			return m, nil
		}
	}
	m.updateViewportStreaming()
	return m, nil
}

// scrollAt scrolls the main viewport or the sub-agent pane depending on which
// half of the terminal the wheel event landed in.
func (m *Model) scrollAt(x, lines int) {
	if pane := m.activePane(); pane != nil && x >= m.width-m.subPaneWidth() {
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
		m.sessionIndex = 0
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
	m.currentResponse = ""
	m.thinkingContent = ""
	m.typewriterPos = 0
	m.thinkingTypewriterPos = 0
	m.thinkingTouched = false
	m.tickCount = 0
	delete(m.expandedThinking, -1)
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
			m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("wrote %s", pending.Path)})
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
		m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("cancelled write to %s", pending.Path)})
		if pending.ToolUseID != "" {
			m.state.UpdateToolResult(pending.ToolUseID, fmt.Sprintf("cancelled write to %s", pending.Path), false)
			return m.startAgentContinue()
		}
		return m, nil
	case "Custom input":
		// Cancel pending, close overlay, let user type freely — no continuation
		m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("cancelled write to %s", pending.Path)})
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
	m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("cancelled write to %s", path)})
	if m.pending != nil && m.pending.ToolUseID != "" {
		m.state.UpdateToolResult(m.pending.ToolUseID, fmt.Sprintf("cancelled write to %s", path), false)
	}
	m.pending = nil
	m.pendingIndex = 0
	m.closeOverlay()
}

func (m Model) startAgentContinue() (tea.Model, tea.Cmd) {
	m.busy = true
	m.currentResponse = ""
	m.thinkingContent = ""
	m.typewriterPos = 0
	m.thinkingTypewriterPos = 0
	m.thinkingTouched = false
	m.tickCount = 0
	delete(m.expandedThinking, -1)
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
	if pane := m.renderSubPane(); pane != "" {
		body = lipgloss.JoinHorizontal(lipgloss.Top, body, pane)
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
		for i, sess := range m.sessionList {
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

func max(a int, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a int, b int) int {
	if a < b {
		return a
	}
	return b
}

// --- tool display helpers ---

// toolInputSummary extracts a concise display string from tool name + input.
// renderDiffLine renders a diff line with colored backgrounds:
// lines starting with "-" get dark red background, "+" get dark green background,
// other lines use the base style.
func renderDiffLine(line string, baseStyle lipgloss.Style) string {
	if strings.HasPrefix(line, "-") {
		return lipgloss.NewStyle().
			Foreground(lipgloss.Color("9")).
			Background(lipgloss.Color("52")).
			Render(line)
	}
	if strings.HasPrefix(line, "+") {
		return lipgloss.NewStyle().
			Foreground(lipgloss.Color("2")).
			Background(lipgloss.Color("22")).
			Render(line)
	}
	return baseStyle.Render(line)
}

func toolInputSummary(name, input string) string {
	if input == "" {
		return ""
	}
	var raw map[string]interface{}
	if err := json.Unmarshal([]byte(input), &raw); err == nil {
		switch name {
		case "run_shell":
			if cmd, ok := raw["command"].(string); ok {
				return truncStr(cmd, 40)
			}
		case "read_file", "write_file", "edit_file", "list_files":
			if path, ok := raw["path"].(string); ok {
				return truncStr(path, 40)
			}
		case "grep":
			pattern, _ := raw["pattern"].(string)
			glob, _ := raw["glob"].(string)
			if glob != "" {
				return truncStr(fmt.Sprintf("%s in %s", pattern, glob), 40)
			}
			return truncStr(pattern, 40)
		case "glob":
			if pattern, ok := raw["pattern"].(string); ok {
				return truncStr(pattern, 40)
			}
		case "mkdir", "delete":
			if path, ok := raw["path"].(string); ok {
				return truncStr(path, 40)
			}
		case "move":
			src, _ := raw["src"].(string)
			dst, _ := raw["dst"].(string)
			return truncStr(src+" -> "+dst, 40)
		case "web_fetch":
			if url, ok := raw["url"].(string); ok {
				return truncStr(url, 40)
			}
		case "todo_write":
			var items []interface{}
			if rawTodos, ok := raw["todos"].([]interface{}); ok {
				items = rawTodos
			}
			done, total := 0, len(items)
			for _, it := range items {
				if m, ok := it.(map[string]interface{}); ok && m["status"] == "completed" {
					done++
				}
			}
			return fmt.Sprintf("%d/%d done", done, total)
		case "sub_agent":
			if task, ok := raw["task"].(string); ok {
				return truncStr(task, 30)
			}
		}
		for k, v := range raw {
			s := fmt.Sprintf("%v", v)
			return truncStr(k+"="+s, 40)
		}
	}
	switch name {
	case "run_shell":
		trimmed := strings.TrimSpace(input)
		if strings.HasPrefix(trimmed, "!") {
			return truncStr(strings.TrimSpace(strings.TrimPrefix(trimmed, "!")), 40)
		}
		return truncStr(trimmed, 40)
	case "read_file", "write_file", "edit_file", "grep":
		parts := strings.SplitN(strings.TrimSpace(input), " ", 2)
		if len(parts) >= 2 {
			return truncStr(parts[1], 40)
		}
	}
	return truncStr(input, 40)
}

func truncStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// truncateOutput keeps the first N lines and shows remaining count.
func truncateOutput(output string, maxLines int) string {
	lines := strings.Split(output, "\n")
	if len(lines) <= maxLines {
		return output
	}
	remaining := len(lines) - maxLines
	return strings.Join(lines[:maxLines], "\n") + fmt.Sprintf("\n  … +%d lines", remaining)
}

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

func RunLineMode(ctx context.Context, runner Runner, manager SessionManager, store SessionStore, applier FileApplier, state *session.State, cfg *config.Config, input *os.File, output *os.File) error {
	scanner := bufio.NewScanner(input)
	fmt.Fprintf(output, "tiny-code line mode (model=%s mode=%s)\n", state.Model, state.Mode)
	if cfg.APIKey() == "" {
		fmt.Fprintln(output, "warning: api_key not configured — set it in ~/.tinycode/keys.json or env TINY_CODE_API_KEY")
	}
	var pending *tools.PendingWrite
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if pending != nil {
			switch strings.ToLower(line) {
			case "y":
				if err := applier.ApplyWrite(pending.Path, pending.Content); err != nil {
					fmt.Fprintf(output, "apply error: %v\n", err)
					if pending.ToolUseID != "" {
						state.UpdateToolResult(pending.ToolUseID, fmt.Sprintf("error: %v", err), true)
					}
				} else {
					fmt.Fprintln(output, "diff applied")
					if pending.ToolUseID != "" {
						state.UpdateToolResult(pending.ToolUseID, "diff applied successfully", false)
					}
				}
				pending = nil
				// Continue the agent loop for LLM-generated tool calls
				contPending := runLineModeContinue(ctx, runner, state, manager, applier, output)
				if contPending != nil {
					pending = contPending
				}
				continue
			case "n":
				fmt.Fprintln(output, "diff cancelled")
				if pending.ToolUseID != "" {
					state.UpdateToolResult(pending.ToolUseID, "cancelled by user", false)
					pending = nil
					contPending := runLineModeContinue(ctx, runner, state, manager, applier, output)
					if contPending != nil {
						pending = contPending
					}
					continue
				}
				pending = nil
				continue
			default:
				fmt.Fprintln(output, "input y or n")
				continue
			}
		}

		// /agent needs config access for listing and switching, which slash
		// commands don't have — handle it before the generic dispatcher.
		if strings.HasPrefix(line, "/agent") {
			arg := strings.TrimSpace(strings.TrimPrefix(line, "/agent"))
			if arg == "" {
				for _, def := range cfg.AgentList() {
					marker := " "
					if def.Name == cfg.Agent.Name {
						marker = "*"
					}
					desc := ""
					if def.Description != "" {
						desc = " — " + def.Description
					}
					fmt.Fprintf(output, "%s %s%s\n", marker, def.Name, desc)
				}
			} else if cfg.SetAgent(arg) {
				if err := cfg.SaveConfigToDisk(); err != nil {
					fmt.Fprintf(output, "save agent error: %v\n", err)
				} else {
					fmt.Fprintf(output, "agent switched to %s\n", arg)
				}
			} else {
				fmt.Fprintf(output, "unknown agent: %s\n", arg)
			}
			continue
		}

		result := slash.Handle(line, state.Mode)
		if result.Handled {
			fmt.Fprintln(output, result.Output)
			if strings.HasPrefix(line, "/mode ") {
				newMode := strings.TrimSpace(strings.TrimPrefix(line, "/mode "))
				parsed := safety.ParseMode(newMode)
				state.Mode = string(parsed)
				// Keep the safety checker in sync — state.Mode is display-only.
				if setter, ok := applier.(ModeSetter); ok {
					setter.SetMode(string(parsed))
				}
				_ = manager.UpdateMode(string(parsed))
			}
			if line == "/clear" {
				_ = manager.ClearCurrent()
			}
			if line == "/new" {
				_, _ = manager.NewSession(state.Mode, state.Model, state.Workspace)
			}
			if result.Exit {
				return nil
			}
			if result.Action == slash.ActionSubmitPrompt {
				// /init: run the generated prompt through the agent below,
				// like a normal user turn.
				if mode := state.Mode; mode == "read" || mode == "plan" {
					fmt.Fprintf(output, "note: current mode is %s — switch with /mode write so AGENTS.md can be saved\n", mode)
				}
				line = result.Data
			} else if result.Action == slash.ActionCompact {
				before := len(state.Messages)
				summary, err := runner.Compact(ctx, state)
				if err != nil {
					fmt.Fprintf(output, "error: %v\n", err)
				} else {
					_ = manager.AppendLine(session.Line{Type: "compact", Content: summary})
					fmt.Fprintf(output, "compacted %d messages into a summary:\n%s\n", before, summary)
				}
				continue
			} else if result.Action == slash.ActionEditMemory {
				fmt.Fprintf(output, "opening an editor is not supported in line mode — edit %s directly\n", result.Data)
				continue
			} else {
				continue
			}
		}

		var lastPending *tools.PendingWrite
		err := runner.Run(ctx, state, line, func(call agent.ToolCall) {
			fmt.Fprintf(output, "[tool] %s (%s)\n", call.Name, call.Duration)
			_ = manager.AppendLine(session.Line{
				Type:       "tool",
				ToolName:   call.Name,
				Duration:   call.Duration.String(),
				ToolOutput: call.Output,
			})
			if call.Pending != nil {
				if call.Pending.IsNew || state.Mode == "bypass" {
					if err := applier.ApplyWrite(call.Pending.Path, call.Pending.Content); err != nil {
						fmt.Fprintf(output, "create error: %v\n", err)
					} else {
						fmt.Fprintf(output, "wrote: %s\n", call.Pending.Path)
					}
				} else {
					lastPending = call.Pending
				}
			}
		}, func(chunk string) error {
			// Line mode prints raw output; skip control-prefixed chunks (thinking
			// and sub-agent replay markers meant for the TUI) to keep pipes clean.
			if strings.HasPrefix(chunk, "\x00thinking:") || strings.HasPrefix(chunk, "\x00subagent:") {
				return nil
			}
			fmt.Fprint(output, chunk)
			return nil
		})
		if err != nil {
			fmt.Fprintf(output, "error: %v\n", err)
			continue
		}
		fmt.Fprintln(output)
		if lastPending != nil {
			pending = lastPending
			fmt.Fprintln(output, pending.Diff)
			fmt.Fprintln(output, "apply diff? [Y] apply  [N] cancel")
		}
	}
	return scanner.Err()
}

// runLineModeContinue continues the agent loop after resolving a pending write in line mode.
func runLineModeContinue(ctx context.Context, runner Runner, state *session.State, manager SessionManager, applier FileApplier, output *os.File) *tools.PendingWrite {
	var lastPending *tools.PendingWrite
	err := runner.Continue(ctx, state, func(call agent.ToolCall) {
		fmt.Fprintf(output, "[tool] %s (%s)\n", call.Name, call.Duration)
		_ = manager.AppendLine(session.Line{
			Type:       "tool",
			ToolName:   call.Name,
			Duration:   call.Duration.String(),
			ToolOutput: call.Output,
		})
		if call.Pending != nil {
			if call.Pending.IsNew || state.Mode == "bypass" {
				if err := applier.ApplyWrite(call.Pending.Path, call.Pending.Content); err != nil {
					fmt.Fprintf(output, "create error: %v\n", err)
				} else {
					fmt.Fprintf(output, "wrote: %s\n", call.Pending.Path)
				}
			} else {
				lastPending = call.Pending
			}
		}
	}, func(chunk string) error {
		if strings.HasPrefix(chunk, "\x00thinking:") || strings.HasPrefix(chunk, "\x00subagent:") {
			return nil
		}
		fmt.Fprint(output, chunk)
		return nil
	})
	if err != nil {
		fmt.Fprintf(output, "error: %v\n", err)
	}
	fmt.Fprintln(output)
	if lastPending != nil {
		fmt.Fprintln(output, lastPending.Diff)
		fmt.Fprintln(output, "apply diff? [Y] apply  [N] cancel")
	}
	return lastPending
}
