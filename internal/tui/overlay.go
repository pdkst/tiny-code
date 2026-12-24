package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tinycode/internal/agent"
	"tinycode/internal/config"
	"tinycode/internal/llm"
	"tinycode/internal/session"
)

// overlay identifies which modal overlay is active
type overlay int

const (
	overlayNone overlay = iota
	overlaySession
	overlayMode
	overlayModel
	overlayEndpointModels
	overlayProvider
	overlayAgent
	overlayPending
	overlayTodo
)

var pendingOptions = []string{"Apply", "Cancel", "Custom input"}

// --- overlay helpers ---

func (m *Model) closeOverlay() {
	m.overlay = overlayNone
	m.configStep = 0
	m.input.SetValue("")
	m.input.Placeholder = "Ask tinycode"
	m.attachments = nil
}

func (m *Model) openOverlay(o overlay) {
	m.overlay = o
	m.closeSlashCompletion()
	m.input.SetValue("")
	m.attachments = nil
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
	case overlayEndpointModels:
		return m.handleEndpointKeys(msg)
	case overlayProvider:
		return m.handleConfigKeys(msg)
	case overlayAgent:
		return m.handleAgentKeys(msg)
	case overlayPending:
		return m.handlePendingKeys(msg)
	case overlayTodo:
		return m.handleTodoKeys(msg)
	}
	return m, nil
}

// handleTodoKeys only closes the read-only task-list overlay.
func (m Model) handleTodoKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC, tea.KeyCtrlT, tea.KeyEnter:
		m.closeOverlay()
		return m, nil
	case tea.KeyRunes:
		if len(msg.Runes) == 1 && msg.Runes[0] == 'q' {
			m.closeOverlay()
		}
	}
	return m, nil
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
	m.refreshStatus("running")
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
		m.refreshStatus("")
		if err := m.cfg.SaveConfigToDisk(); err != nil {
			m.appendLine(session.Line{Type: "error", Content: fmt.Sprintf("save config: %v", err)})
		}
		m.closeOverlay()
		return m, nil
	}
	return m, nil
}

// --- endpoint model picker (/models) ---

// fetchEndpointModelsCmd queries the provider /models endpoint off the UI
// thread; the result lands back as endpointModelsMsg (picker update or save).
func (m Model) fetchEndpointModelsCmd(save bool) tea.Cmd {
	cfg := m.cfg
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		models, err := llm.ListModels(ctx, cfg)
		return endpointModelsMsg{models: models, err: err, save: save}
	}
}

// handleEndpointModels applies the fetched /models result: save=true merges
// into models.json and reports to the conversation; otherwise it fills the
// picker overlay list (or its error state).
func (m Model) handleEndpointModels(msg endpointModelsMsg) tea.Model {
	if msg.save {
		if msg.err != nil {
			m.appendLine(session.Line{Type: "error", Content: "拉取端点模型失败: " + msg.err.Error()})
			return m
		}
		added, err := m.cfg.MergeEndpointModels(m.cfg.Provider.Type, msg.models)
		if err != nil {
			m.appendLine(session.Line{Type: "error", Content: fmt.Sprintf("保存 models.json: %v（本次新增 %d 个）", err, added)})
			return m
		}
		m.appendLine(session.Line{Type: "system", Content: fmt.Sprintf("已合并端点模型到 models.json：共 %d 个，新增 %d 个", len(msg.models), added)})
		return m
	}
	m.endpointLoading = false
	if msg.err != nil {
		m.endpointErr = msg.err.Error()
		return m
	}
	if len(msg.models) == 0 {
		m.endpointErr = "端点未返回任何模型"
		return m
	}
	m.endpointModels = msg.models
	return m
}

func (m Model) handleEndpointKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.closeOverlay()
		return m, nil
	}
	if m.endpointLoading || m.endpointErr != "" || len(m.endpointModels) == 0 {
		return m, nil
	}
	switch msg.Type {
	case tea.KeyUp:
		if m.endpointIndex > 0 {
			m.endpointIndex--
		}
	case tea.KeyDown:
		if m.endpointIndex < len(m.endpointModels)-1 {
			m.endpointIndex++
		}
	case tea.KeyEnter:
		selected := m.endpointModels[m.endpointIndex]
		m.cfg.Model.Name = selected.ID
		m.state.Model = selected.ID
		m.refreshStatus("")
		if err := m.cfg.SaveConfigToDisk(); err != nil {
			m.appendLine(session.Line{Type: "error", Content: fmt.Sprintf("save config: %v", err)})
		}
		m.closeOverlay()
	}
	return m, nil
}

// renderEndpointModels paints the live /models picker: loading hint, error
// message, or the same SelectList flavor as /model with the active model
// highlighted.
func (m Model) renderEndpointModels() string {
	if m.endpointLoading {
		lines := []string{
			styleBold.Render("Endpoint models:"),
			styleHint.Render("  正在从端点拉取模型列表…（Esc 取消）"),
		}
		return lipgloss.NewStyle().Padding(1, 2).Render(strings.Join(lines, "\n"))
	}
	if m.endpointErr != "" {
		lines := []string{
			styleBold.Render("Endpoint models:"),
			styleError.Render("  拉取失败: " + m.endpointErr),
			styleHint.Render("  Esc 关闭"),
		}
		return lipgloss.NewStyle().Padding(1, 2).Render(strings.Join(lines, "\n"))
	}
	labels := make([]string, len(m.endpointModels))
	current := ""
	for i, info := range m.endpointModels {
		labels[i] = modelSelectLabel(info)
		if info.ID == m.state.Model {
			current = labels[i]
		}
	}
	return renderSelectList("Endpoint models (↑↓ select, Enter switch, Esc cancel):", labels, current, m.endpointIndex)
}

// agentSelectLabel renders an agent row as "name — description  [source]".
func agentSelectLabel(def config.AgentDef) string {
	label := def.Name
	if def.Description != "" {
		label += " — " + def.Description
	}
	if def.Source != "" && def.Source != "builtin" {
		label += "  [" + def.Source + "]"
	}
	return label
}

// renderAgentList paints the agent pool picker: the same definitions power the
// main-conversation persona and the sub_agent subagent_type catalog.
func (m Model) renderAgentList() string {
	agents := m.cfg.AgentList()
	items := make([]string, 0, len(agents)+6)
	items = append(items, styleBold.Render("Agent（↑↓ 选择，Enter 切主对话人设，Esc 取消）:"))
	items = append(items, styleHint.Render("sub_agent 可用 subagent_type 任选以下类型执行"))
	items = append(items, "")
	for i, def := range agents {
		marker := "  "
		if i == m.agentIndex {
			marker = "> "
		}
		label := agentSelectLabel(def)
		if def.Name == m.cfg.Agent.Name {
			label = styleCurrent.Render(label + " (主对话)")
		} else {
			label = styleItem.Render(label)
		}
		if i == m.agentIndex {
			items = append(items, styleSelected.Render(marker+label))
			continue
		}
		items = append(items, marker+label)
	}
	return lipgloss.NewStyle().Padding(1, 2).Render(strings.Join(items, "\n"))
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
			m.refreshStatus("")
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
			m.refreshStatus("")
			return m, nil
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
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
	case overlayEndpointModels:
		return m.renderEndpointModels()
	case overlayProvider:
		return m.renderConfigStep()
	case overlayAgent:
		return m.renderAgentList()
	case overlayPending:
		return renderSelectList("Pending write (↑↓ select, Enter confirm, Esc cancel):", pendingOptions, "", m.pendingIndex)
	case overlayTodo:
		return m.renderTodoList()
	}
	return ""
}

// renderTodoList paints the session task list (same data the model maintains
// via todo_write) as a read-only overlay, Claude Code Ctrl+T style.
func (m Model) renderTodoList() string {
	items := m.todos.Items()
	lines := make([]string, 0, len(items)+4)
	if len(items) == 0 {
		lines = append(lines, styleBold.Render("任务清单（Ctrl+T/Esc 关闭）"),
			styleHint.Render("  暂无任务 — 模型会通过 todo_write 维护多步任务清单"),
		)
	} else {
		done := 0
		lines = append(lines, styleBold.Render("任务清单（Ctrl+T/Esc 关闭）"), "")
		for _, it := range items {
			mark, style := "[ ]", styleItem
			switch it.Status {
			case "in_progress":
				mark, style = "[~]", styleSelected
			case "completed":
				mark, style, done = "[x]", styleDim, done+1
			}
			lines = append(lines, style.Render("  "+mark+" "+it.Content))
		}
		lines = append(lines, "", styleHint.Render(fmt.Sprintf("  %d/%d 已完成", done, len(items))))
	}
	return lipgloss.NewStyle().Padding(1, 2).Render(strings.Join(lines, "\n"))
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
