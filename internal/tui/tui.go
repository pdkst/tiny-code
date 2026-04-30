package tui

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tiny-code/internal/agent"
	"tiny-code/internal/session"
	"tiny-code/internal/slash"
	"tiny-code/internal/tools"
)

type Runner interface {
	Run(context.Context, *session.State, string, func(agent.ToolCall), func(string) error) error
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
	store       SessionStore
	applier     FileApplier
	state       *session.State
	input       textinput.Model
	lines       []string
	status      string
	width       int
	height      int
	cancel      context.CancelFunc
	busy        bool
	interrupted bool
	events      chan tea.Msg
	pending     *tools.PendingWrite
}

type outputMsg string

type errMsg struct{ err error }

type doneMsg struct{}

type toolMsg struct{ call agent.ToolCall }

func NewModel(ctx context.Context, runner Runner, store SessionStore, applier FileApplier, state *session.State) Model {
	input := textinput.New()
	input.Placeholder = "Ask tiny-code"
	input.Focus()
	input.CharLimit = 4000
	input.Width = 80
	return Model{
		ctx:     ctx,
		runner:  runner,
		store:   store,
		applier: applier,
		state:   state,
		input:   input,
		lines:   []string{"tiny-code ready"},
		status:  fmt.Sprintf("model=%s workspace=%s mode=%s", state.Model, state.Workspace, state.Mode),
		events:  make(chan tea.Msg, 256),
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, m.waitForEvent())
}

func (m Model) waitForEvent() tea.Cmd {
	return func() tea.Msg {
		return <-m.events
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.input.Width = max(20, msg.Width-4)
		return m, m.waitForEvent()
	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC:
			return m, tea.Quit
		case tea.KeyEsc:
			if m.cancel != nil {
				m.cancel()
				m.cancel = nil
				m.busy = false
				m.interrupted = true
				m.state.Interrupted = true
				m.lines = append(m.lines, "[interrupt] cancelled current operation")
				m.status = fmt.Sprintf("model=%s workspace=%s mode=%s interrupted", m.state.Model, m.state.Workspace, m.state.Mode)
				return m, m.waitForEvent()
			}
		case tea.KeyEnter:
			if m.pending != nil {
				value := strings.TrimSpace(strings.ToLower(m.input.Value()))
				if value == "y" {
					if err := m.applier.ApplyWrite(m.pending.Path, m.pending.Content); err != nil {
						m.lines = append(m.lines, "apply error: "+err.Error())
					} else {
						m.lines = append(m.lines, "pending diff applied")
					}
				} else {
					m.lines = append(m.lines, "pending diff cancelled")
				}
				if err := m.store.Save(m.state); err != nil {
					m.lines = append(m.lines, "save error: "+err.Error())
				}
				m.pending = nil
				m.input.SetValue("")
				return m, m.waitForEvent()
			}
			if m.busy {
				return m, m.waitForEvent()
			}
			value := strings.TrimSpace(m.input.Value())
			if value == "" {
				return m, m.waitForEvent()
			}
			result := slash.Handle(value, m.state)
			if result.Handled {
				if setter, ok := m.applier.(ModeSetter); ok && strings.HasPrefix(value, "/mode ") {
					setter.SetMode(strings.TrimSpace(strings.TrimPrefix(value, "/mode ")))
				}
				m.lines = append(m.lines, "> "+value, result.Output)
				m.input.SetValue("")
				m.status = fmt.Sprintf("model=%s workspace=%s mode=%s", m.state.Model, m.state.Workspace, m.state.Mode)
				if err := m.store.Save(m.state); err != nil {
					m.lines = append(m.lines, "save error: "+err.Error())
				}
				if result.Exit {
					return m, tea.Quit
				}
				return m, m.waitForEvent()
			}
			m.lines = append(m.lines, "> "+value, "")
			m.input.SetValue("")
			m.busy = true
			m.interrupted = false
			m.state.Interrupted = false
			m.status = fmt.Sprintf("model=%s workspace=%s mode=%s running", m.state.Model, m.state.Workspace, m.state.Mode)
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
			return m, m.waitForEvent()
		}
	case outputMsg:
		if len(m.lines) == 0 {
			m.lines = append(m.lines, string(msg))
		} else {
			m.lines[len(m.lines)-1] += string(msg)
		}
		return m, m.waitForEvent()
	case toolMsg:
		m.lines = append(m.lines, fmt.Sprintf("[tool] %s (%s)", msg.call.Name, msg.call.Duration))
		if msg.call.Pending != nil {
			m.pending = msg.call.Pending
			m.lines = append(m.lines, msg.call.Pending.Diff, "apply diff? input y/n and press Enter")
		}
		return m, m.waitForEvent()
	case errMsg:
		m.busy = false
		m.cancel = nil
		m.lines = append(m.lines, "error: "+msg.err.Error())
		m.status = fmt.Sprintf("model=%s workspace=%s mode=%s error", m.state.Model, m.state.Workspace, m.state.Mode)
		_ = m.store.Save(m.state)
		return m, m.waitForEvent()
	case doneMsg:
		m.busy = false
		m.cancel = nil
		m.status = fmt.Sprintf("model=%s workspace=%s mode=%s", m.state.Model, m.state.Workspace, m.state.Mode)
		if err := m.store.Save(m.state); err != nil {
			m.lines = append(m.lines, "save error: "+err.Error())
		}
		return m, m.waitForEvent()
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, tea.Batch(cmd, m.waitForEvent())
}

func (m Model) View() string {
	content := strings.Join(m.lines, "\n")
	statusStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("205")).Bold(true)
	inputStyle := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	body := lipgloss.NewStyle().Padding(1, 1).Render(content)
	return lipgloss.JoinVertical(lipgloss.Left,
		statusStyle.Render(m.status),
		body,
		inputStyle.Render(m.input.View()),
	)
}

func max(a int, b int) int {
	if a > b {
		return a
	}
	return b
}

func Run(ctx context.Context, runner Runner, store SessionStore, applier FileApplier, state *session.State) error {
	if !isTerminal() {
		return RunLineMode(ctx, runner, store, applier, state, os.Stdin, os.Stdout)
	}
	options := []tea.ProgramOption{tea.WithInput(os.Stdin), tea.WithOutput(os.Stdout), tea.WithAltScreen()}
	program := tea.NewProgram(NewModel(ctx, runner, store, applier, state), options...)
	_, err := program.Run()
	return err
}

func RunLineMode(ctx context.Context, runner Runner, store SessionStore, applier FileApplier, state *session.State, input *os.File, output *os.File) error {
	scanner := bufio.NewScanner(input)
	fmt.Fprintf(output, "tiny-code line mode ready (model=%s workspace=%s mode=%s)\n", state.Model, state.Workspace, state.Mode)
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
				} else {
					fmt.Fprintln(output, "pending diff applied")
				}
			case "n":
				fmt.Fprintln(output, "pending diff cancelled")
			default:
				fmt.Fprintln(output, "please input y or n")
				continue
			}
			if err := store.Save(state); err != nil {
				fmt.Fprintf(output, "save error: %v\n", err)
			}
			pending = nil
			continue
		}
		result := slash.Handle(line, state)
		if result.Handled {
			if setter, ok := applier.(ModeSetter); ok && strings.HasPrefix(line, "/mode ") {
				setter.SetMode(strings.TrimSpace(strings.TrimPrefix(line, "/mode ")))
			}
			fmt.Fprintln(output, result.Output)
			if err := store.Save(state); err != nil {
				fmt.Fprintf(output, "save error: %v\n", err)
			}
			if result.Exit {
				return nil
			}
			continue
		}
		var lastPending *tools.PendingWrite
		err := runner.Run(ctx, state, line, func(call agent.ToolCall) {
			fmt.Fprintf(output, "[tool] %s (%s)\n", call.Name, call.Duration)
			if call.Pending != nil {
				lastPending = call.Pending
			}
		}, func(chunk string) error {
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
			fmt.Fprintln(output, "apply diff? input y/n")
		}
		if err := store.Save(state); err != nil {
			fmt.Fprintf(output, "save error: %v\n", err)
		}
	}
	return scanner.Err()
}

func isTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}
