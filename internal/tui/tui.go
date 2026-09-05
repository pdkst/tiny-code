package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"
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
	mdCache      map[string]string
	mdCacheWidth int
	// Last content pushed into the viewport (skip redundant re-wraps)
	lastViewport string
	// Pending write overlay
	pendingIndex int
}

type outputMsg string
type errMsg struct{ err error }
type doneMsg struct{}
type toolMsg struct{ call agent.ToolCall }
type sessionsLoadedMsg struct{ sessions []session.Session }
type renderTickMsg time.Time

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
	input.CharLimit = 4000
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
		status:           buildStatus(cfg.Agent.Name, state.Model, state.Workspace, state.Mode),
		events:           make(chan tea.Msg, 256),
		expandedTools:    make(map[int]bool),
		expandedThinking: make(map[int]bool),
		toggleTargets:    make(map[int]toggleLine),
		mdCache:          make(map[string]string),
	}
}

func buildStatus(agent, model, workspace, mode string) string {
	return fmt.Sprintf("agent=%s model=%s mode=%s | %s", agent, model, mode, workspace)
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode)
	m.updateViewport()
	return nil
}

func (m *Model) ClearSession() error {
	_ = m.manager.ClearCurrent()
	m.state.Messages = nil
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode)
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode)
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode)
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode)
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
	lines := m.manager.CurrentLines()
	m.toggleTargets = make(map[int]toggleLine)
	var result []string
	whiteDot := lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Render("●")
	greenDot := lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Render("●")
	redDot := lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render("●")
	grayDot := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render("●")

	// contentRow tracks the cumulative viewport ROW index. toggleTargets must
	// be keyed by rows as the viewport actually displays them: bubbles'
	// viewport soft-wraps any content line wider than its width into multiple
	// rows, so counting only "\n" shifts every toggle below a wide line (tool
	// outputs, long user messages) and clicks land on the wrong row.
	vw := m.viewport.Width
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
	// toggleAt records a toggle target at the last row that appendContent(s)
	// will occupy, before any further content is appended.
	toggleAt := func(target toggleLine, s string) {
		rows := rowsOf(s)
		result = append(result, s)
		m.toggleTargets[contentRowNo+rows-1] = target
		contentRowNo += rows
	}

	for i, line := range lines {
		switch line.Type {
		case "user":
			userStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("15")).PaddingLeft(2)
			appendContent(whiteDot + " " + userStyle.Render(line.Content))
		case "assistant":
			contentWidth := max(20, m.viewport.Width-4)
			assistantStyle := lipgloss.NewStyle().PaddingLeft(2).Width(contentWidth)
			// Thinking happens before the answer is spoken, so it renders above
			// the assistant message (and can be collapsed back to its label).
			if line.Thinking != "" {
				thinkingToggle := "▸ thinking"
				if m.expandedThinking[i] {
					thinkingToggle = "▾ thinking"
				}
				thinkingStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(2)
				toggleAt(toggleLine{kind: "thinking", lineIndex: i}, grayDot+" "+thinkingStyle.Render(thinkingToggle))
				if m.expandedThinking[i] {
					thinkingStyleExpanded := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(4).Width(contentWidth)
					appendContent(thinkingStyleExpanded.Render(line.Thinking))
				}
			}
			rendered := m.renderMarkdownCached(line.Content)
			appendContent(whiteDot + " " + assistantStyle.Render(rendered))
		case "tool":
			dot := greenDot
			if line.Failed {
				dot = redDot
			}
			toolStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
			if line.Failed {
				toolStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
			}
			summary := toolInputSummary(line.ToolName, line.ToolInput)
			toolLine := toolStyle.PaddingLeft(2).Render(fmt.Sprintf("%s(%s)", line.ToolName, summary))
			appendContent(dot + " " + toolLine)
			if line.ToolOutput != "" {
				outputStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("7"))
				if line.Failed {
					outputStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
				}
				outputText := truncateOutput(line.ToolOutput, 5)
				if m.expandedTools[i] {
					outputText = line.ToolOutput
				}
				outputLines := strings.Split(outputText, "\n")
				for j, ol := range outputLines {
					// Diff lines: color by prefix
					rendered := renderDiffLine(ol, outputStyle)
					if j == 0 {
						appendContent("  ⎿ " + rendered)
					} else {
						appendContent("    " + rendered)
					}
				}
			}
		case "slash":
			appendContent(lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Render(line.Content))
		case "system":
			appendContent(grayDot + " " + lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(2).Render(line.Content))
		case "clear":
			appendContent(lipgloss.NewStyle().Foreground(lipgloss.Color("14")).Render("--- session cleared ---"))
		case "error":
			appendContent(redDot + " " + styleError.PaddingLeft(2).Render(line.Content))
		case "pending":
			appendContent(line.Content)
		}
	}
	// Streaming block: thinking usually arrives first and must stay visible
	// while it streams (typewriter), independent of whether answer text has
	// started. Both blocks are gated on their own content, not on each other.
	if m.currentResponse != "" || m.thinkingContent != "" {
		contentWidth := max(20, m.viewport.Width-4)
		if m.thinkingContent != "" {
			thinkingToggle := "▸ thinking"
			if m.expandedThinking[-1] {
				thinkingToggle = "▾ thinking"
			}
			thinkingStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(2)
			toggleAt(toggleLine{kind: "thinking", lineIndex: -1}, grayDot+" "+thinkingStyle.Render(thinkingToggle))
			if m.expandedThinking[-1] {
				thinkingStyleExpanded := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).PaddingLeft(4).Width(contentWidth)
				appendContent(thinkingStyleExpanded.Render(visibleSlice(m.thinkingContent, m.thinkingTypewriterPos)))
			}
		}
		if m.currentResponse != "" {
			rendered := m.renderMarkdownStream(visibleSlice(m.currentResponse, m.typewriterPos))
			assistantStyle := lipgloss.NewStyle().PaddingLeft(2).Width(contentWidth)
			appendContent(whiteDot + " " + assistantStyle.Render(rendered))
		}
	} else if m.busy {
		dots := strings.Repeat(".", m.thinkingPhase+1)
		appendContent(grayDot + " " + styleDim.PaddingLeft(2).Render("thinking"+dots))
	}
	return strings.Join(result, "\n")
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
		return m, m.startRenderTick()
	case sessionsLoadedMsg:
		m.sessionList = msg.sessions
		return m, nil
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.input.Width = max(20, msg.Width-4)
		viewportHeight := max(5, msg.Height-statusBarHeight-inputBoxHeight)
		m.viewport = viewport.New(msg.Width-4, viewportHeight)
		m.mdRenderer = nil // invalidate cached renderer for new width
		m.updateViewport()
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
		m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode) + " error"
		return m, nil
	case doneMsg:
		m.busy = false
		m.cancel = nil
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
		m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode)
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
			m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode) + " interrupted"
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
	case tea.KeyEnter:
		return m.handleEnterKey()
	}
	// Pass unhandled keys to input for typing
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.refreshSlashCompletion()
	return m, cmd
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
		m.updateViewport()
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
					m.updateViewport()
					return m, nil
				}
			}
			// Then try tool expansion
			for i := len(lines) - 1; i >= 0; i-- {
				if lines[i].Type == "tool" {
					m.expandedTools[i] = !m.expandedTools[i]
					m.updateViewport()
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

// handleMouse toggles a clickable element (currently the thinking header)
// when the user clicks on it. Clicking "▸ thinking" expands the thinking
// content; clicking "▾ thinking" collapses it back to the label.
func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	if m.overlay != overlayNone {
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
	}
	m.updateViewport()
	return m, nil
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode) + " running"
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
	m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode) + " running"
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
		m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode)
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
			m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode)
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
			m.status = buildStatus(m.cfg.Agent.Name, m.state.Model, m.state.Workspace, m.state.Mode)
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
			// Show the diff preview prominently with colored lines
			diffView := ""
			if m.pending != nil && m.pending.Diff != "" {
				diffLines := strings.Split(m.pending.Diff, "\n")
				var rendered []string
				for _, dl := range diffLines {
					rendered = append(rendered, renderDiffLine(dl, lipgloss.NewStyle().Foreground(lipgloss.Color("7"))))
				}
				diffStyle := lipgloss.NewStyle().Padding(0, 1)
				diffView = diffStyle.Render(strings.Join(rendered, "\n"))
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
// renderMarkdownCached renders markdown using a cached glamour renderer and a
// per-content result cache. Session history is immutable, so every repaint
// during streaming hits the cache instead of re-running glamour (which is by
// far the hottest path on long sessions). Falls back to plain text on error.
func (m *Model) renderMarkdownCached(content string) string {
	if content == "" {
		return ""
	}
	width := max(20, m.viewport.Width-4)
	if m.mdCache == nil || m.mdCacheWidth != width {
		m.mdCache = make(map[string]string)
		m.mdCacheWidth = width
	}
	if rendered, ok := m.mdCache[content]; ok {
		return rendered
	}
	rendered := m.renderMarkdownWith(content, width)
	// Crude size cap: drop the cache rather than growing without bound.
	if len(m.mdCache) >= 512 {
		m.mdCache = make(map[string]string)
	}
	m.mdCache[content] = rendered
	return rendered
}

// renderMarkdownStream is for the growing streaming prefix, which changes on
// every tick and would only churn the cache.
func (m *Model) renderMarkdownStream(content string) string {
	if content == "" {
		return ""
	}
	return m.renderMarkdownWith(content, max(20, m.viewport.Width-4))
}

func (m *Model) renderMarkdownWith(content string, width int) string {
	if m.mdRenderer == nil || m.mdWidth != width {
		renderer, err := glamour.NewTermRenderer(
			glamour.WithStyles(styles.DarkStyleConfig),
			glamour.WithWordWrap(width),
		)
		if err != nil {
			return content
		}
		m.mdRenderer = renderer
		m.mdWidth = width
	}
	rendered, err := m.mdRenderer.Render(content)
	if err != nil {
		return content
	}
	return strings.TrimSpace(rendered)
}

// renderMarkdown is a standalone fallback that creates a renderer per call.
// Prefer renderMarkdownCached for repeated use (e.g., during streaming).
func renderMarkdown(content string, width int) string {
	if content == "" {
		return ""
	}
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStyles(styles.DarkStyleConfig),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return content
	}
	rendered, err := renderer.Render(content)
	if err != nil {
		return content
	}
	return strings.TrimSpace(rendered)
}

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
		case "search_text":
			needle, _ := raw["needle"].(string)
			glob, _ := raw["glob"].(string)
			if glob != "" {
				return truncStr(fmt.Sprintf("%s in %s", needle, glob), 40)
			}
			return truncStr(needle, 40)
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
	case "read_file", "write_file", "edit_file", "search_text":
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
			continue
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
			// Line mode prints raw output; skip thinking chunks (they carry a
			// \x00thinking: marker meant for the TUI) to keep pipes clean.
			if strings.HasPrefix(chunk, "\x00thinking:") {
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
		if strings.HasPrefix(chunk, "\x00thinking:") {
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
