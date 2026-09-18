package tui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"tiny-code/internal/agent"
	"tiny-code/internal/config"
	"tiny-code/internal/safety"
	"tiny-code/internal/session"
	"tiny-code/internal/slash"
	"tiny-code/internal/tools"
)

// lineMode carries the shared state of the pipe/line runner so the initial
// run and the pending-write continuations reuse the same tool/emit plumbing
// instead of duplicating callbacks.
type lineMode struct {
	ctx         context.Context
	runner      Runner
	state       *session.State
	manager     SessionManager
	applier     FileApplier
	out         io.Writer
	lastPending *tools.PendingWrite
}

func (lm *lineMode) onTool(call agent.ToolCall) {
	fmt.Fprintf(lm.out, "[tool] %s (%s)\n", call.Name, call.Duration)
	_ = lm.manager.AppendLine(session.Line{
		Type:       "tool",
		ToolName:   call.Name,
		Duration:   call.Duration.String(),
		ToolOutput: call.Output,
	})
	if call.Pending != nil {
		if call.Pending.IsNew || lm.state.Mode == "bypass" {
			if err := lm.applier.ApplyWrite(call.Pending.Path, call.Pending.Content); err != nil {
				fmt.Fprintf(lm.out, "create error: %v\n", err)
			} else {
				fmt.Fprintf(lm.out, "wrote: %s\n", call.Pending.Path)
			}
		} else {
			lm.lastPending = call.Pending
		}
	}
}

func (lm *lineMode) emit(chunk string) error {
	// Line mode prints raw output; skip control-prefixed chunks (thinking and
	// sub-agent replay markers meant for the TUI) to keep pipes clean.
	if strings.HasPrefix(chunk, "\x00thinking:") || strings.HasPrefix(chunk, "\x00subagent:") {
		return nil
	}
	fmt.Fprint(lm.out, chunk)
	return nil
}

// continueLoop resumes the agentic loop after a pending write was resolved;
// it returns the next pending write if the continued run produced one.
func (lm *lineMode) continueLoop() *tools.PendingWrite {
	if err := lm.runner.Continue(lm.ctx, lm.state, lm.onTool, lm.emit); err != nil {
		fmt.Fprintf(lm.out, "error: %v\n", err)
	}
	fmt.Fprintln(lm.out)
	p := lm.lastPending
	lm.lastPending = nil
	return p
}

func RunLineMode(ctx context.Context, runner Runner, manager SessionManager, store SessionStore, applier FileApplier, state *session.State, cfg *config.Config, input *os.File, output *os.File) error {
	scanner := bufio.NewScanner(input)
	fmt.Fprintf(output, "tiny-code line mode (model=%s mode=%s)\n", state.Model, state.Mode)
	if cfg.APIKey() == "" {
		fmt.Fprintln(output, "warning: api_key not configured — set it in ~/.tinycode/keys.json or env TINY_CODE_API_KEY")
	}
	lm := &lineMode{ctx: ctx, runner: runner, state: state, manager: manager, applier: applier, out: output}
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
				pending = lm.continueLoop()
				continue
			case "n":
				fmt.Fprintln(output, "diff cancelled")
				if pending.ToolUseID != "" {
					state.UpdateToolResult(pending.ToolUseID, "cancelled by user", false)
					pending = nil
					pending = lm.continueLoop()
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
				fmt.Fprintln(output, "agents (sub_agent 可用 subagent_type 任选以下类型):")
				for _, def := range cfg.AgentList() {
					marker := " "
					if def.Name == cfg.Agent.Name {
						marker = "*"
					}
					desc := ""
					if def.Description != "" {
						desc = " — " + def.Description
					}
					source := ""
					if def.Source != "" && def.Source != "builtin" {
						source = " [" + def.Source + "]"
					}
					fmt.Fprintf(output, "%s %s%s%s\n", marker, def.Name, desc, source)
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
			} else if result.Action == slash.ActionShowTodos {
				if result.Data != "" {
					fmt.Fprintln(output, result.Data)
				}
				continue
			} else if result.Action == slash.ActionExportSession {
				content := session.ExportMarkdown(manager.CurrentLines())
				target := result.Data
				if dir := filepath.Dir(target); dir != "" && dir != "." {
					_ = os.MkdirAll(dir, 0o755)
				}
				if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
					fmt.Fprintf(output, "export failed: %v\n", err)
				} else {
					fmt.Fprintf(output, "已导出会话到 %s\n", target)
				}
				continue
			} else if result.Action == slash.ActionCopyLastReply {
				fmt.Fprintln(output, "copy is not supported in line mode")
				continue
			} else {
				continue
			}
		}

		lm.lastPending = nil
		err := runner.Run(ctx, state, line, lm.onTool, lm.emit)
		if err != nil {
			fmt.Fprintf(output, "error: %v\n", err)
			continue
		}
		fmt.Fprintln(output)
		if lm.lastPending != nil {
			pending = lm.lastPending
			lm.lastPending = nil
			fmt.Fprintln(output, pending.Diff)
			fmt.Fprintln(output, "apply diff? [Y] apply  [N] cancel")
		}
	}
	return scanner.Err()
}
